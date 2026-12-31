package fleet_test

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// line runs a command line in a conversation as the client behind own.
func line(t *testing.T, own agentv1connect.AgentServiceClient, id, text string) {
	t.Helper()
	if _, err := own.Command(background(t), &agentv1.CommandRequest{SessionId: id, Line: text}); err != nil {
		t.Fatal(err)
	}
}

// refused waits for the notice that an action failed and why.
func refused(r *harness.Rig, title, why string) {
	r.T.Helper()
	r.See(title)
	r.See(why)
}

// TestAnotherWindowHoldsIt drives every control of a conversation that another window holds. The server refuses each, the window says why,
// and nothing changes.
func TestAnotherWindowHoldsIt(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Prepare = nested(t)
			r, model := start(t, o)
			hold := make(chan struct{})
			defer close(hold)
			work(model, hold, hold)
			sent, err := agent(r).Send(background(t), &agentv1.SendRequest{Text: "Start the work", Start: &agentv1.NewSession{}})
			if err != nil {
				t.Fatal(err)
			}
			id := sent.GetSessionId()
			for _, text := range []string{"/goal Ship the parser", "/goal add The README names it", "/goal gate add true", "/loop 10m Look at the build --later"} {
				line(t, agent(r), id, text)
			}
			running(r, id, 3)
			before := controls(r, id)
			goTo(r, id)

			const held = "open in another"
			r.Keys("alt+u")
			r.See("3 running")
			focused(r, "tree Subagents")
			do(r, "Stop new ones")
			refused(r, "Pause new subagents failed", held)
			r.Shot("held-" + name)
			do(r, "Stop")
			refused(r, "Stop the subagent failed", held)
			do(r, "Steer")
			r.See("It reads this at its next step")
			r.Type("Leave out the generated parser")
			r.Keys("enter")
			r.Until("the refusal in the form", func() bool { return r.Shows("Leave out the generated parser") && strings.Contains(r.Text(), "window") })
			r.Shot("steer-refused-" + name)
			r.Keys("esc", "esc")
			if now := subagents(r, id); now.GetPaused() || len(now.GetSubagents()) != 3 || asked(model, "Leave out the generated parser") {
				t.Fatalf("A refused action went through: %v", now)
			}

			r.Keys("f6")
			focused(r, "listbox Goal and repeats")
			r.Keys("home")
			do(r, "Pause")
			refused(r, "Pause the goal failed", held)
			do(r, "Clear")
			confirm(r, "Clear this goal?")
			refused(r, "Clear the goal failed", held)
			r.Keys("home", "down")
			do(r, "Remove")
			refused(r, "Remove the criterion failed", held)
			do(r, "Remove all")
			confirm(r, "Remove every criterion?")
			refused(r, "Remove every criterion failed", held)
			r.Keys("down")
			do(r, "Remove")
			refused(r, "Remove the check failed", held)
			do(r, "Remove all")
			confirm(r, "Remove every check?")
			refused(r, "Remove every check failed", held)
			r.Keys("down")
			do(r, "Pause")
			refused(r, "The change failed", held)

			for _, form := range []struct{ command, about, text string }{{"Add criterion", "The goal is reached only once this is met too.", "One more"},
				{"Add check", "The command runs in the folder", "false"}, {"New goal", "It takes the place of", "Another goal"}} {
				do(r, form.command)
				r.See(form.about)
				r.Type(form.text)
				if r.Keys("enter"); form.command == "New goal" {
					r.Keys("ctrl+enter")
				}
				r.Until("the refusal in the form", func() bool { return r.Shows(form.about) && r.Shows("Clone it") && r.Shows(form.text) })
				r.Keys("esc")
				r.Gone(form.about)
			}
			after := controls(r, id)
			if after.GetGoal().GetText() != "Ship the parser" || after.GetGoal().GetStatus() != before.GetGoal().GetStatus() ||
				!slices.Equal(after.GetGoal().GetSubgoals(), before.GetGoal().GetSubgoals()) || !slices.Equal(gates(after.GetGoal()), gates(before.GetGoal())) ||
				after.GetAutomations()[0].GetStatus() != "active" {
				t.Fatalf("A refused action went through: %v", after)
			}

			line(t, agent(r), id, "/goal pause")
			r.Keys("home")
			do(r, "Resume with 20 turns")
			refused(r, "Resume the goal failed", held)
		})
	}
}

// TestItChangedMeanwhile acts on what another client changed a moment before the person did.
func TestItChangedMeanwhile(t *testing.T) {
	r, model := start(t, harness.Options{})
	hold := make(chan struct{})
	defer close(hold)
	model.On("Ship the parser", harness.Say{Until: hold, Text: "I begin."})
	r.Keys("f6")
	do(r, "Set a goal")
	r.See("What the agent achieves")
	r.Type("Ship the parser")
	r.Keys("ctrl+enter")
	id := session(r)
	focused(r, "listbox Goal and repeats")
	own := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn())

	// The goal the person was asked about is another one by the time they answer.
	r.Keys("home")
	do(r, "Clear")
	r.See("Clear this goal?")
	line(t, own, id, "/goal Ship the printer")
	confirm(r, "Clear this goal?")
	r.See("Another goal took the place")
	goalIs(r, id, "the other goal to stay", func(g *agentv1.Goal) bool { return g.GetText() == "Ship the printer" })
	r.See("Ship the pri") // The notice covers the rest.

	// It ends while the person fills in a form about it.
	for _, form := range []struct{ command, about, why string }{{"Add criterion", "The goal is reached only once this is met too.", "No goal is set."},
		{"Add term", "The goal starts again with this term", "The goal ended in the meantime"}} {
		do(r, form.command)
		r.See(form.about)
		if form.command == "Add term" {
			r.TabTo("textbox", "Term")
		}
		r.Type("It is fast")
		line(t, own, id, "/goal clear")
		r.Keys("enter")
		r.See(form.why)
		if !r.Shows("It is fast") {
			t.Fatalf("The form lost what was typed.\n%s", r.Text())
		}
		r.Keys("esc")
		r.Gone(form.about)
		line(t, own, id, "/goal Ship the printer")
		goalIs(r, id, "the goal to be back", func(g *agentv1.Goal) bool { return g != nil })
		r.Until("the list to have the keyboard", func() bool {
			if r.Focus() != "listbox Goal and repeats" {
				r.Keys("tab")
			}
			return r.Focus() == "listbox Goal and repeats"
		})
	}
}

// TestSubagentEndedMeanwhile steers and reads a subagent that ended while the person was typing.
func TestSubagentEndedMeanwhile(t *testing.T) {
	r, model := start(t, harness.Options{Prepare: nested(t)})
	survey, count := make(chan struct{}), make(chan struct{})
	work(model, survey, count)
	say(r, "Start the work")
	id := session(r)
	running(r, id, 3)
	r.Keys("alt+u")
	r.See("3 running")
	focused(r, "tree Subagents")
	do(r, "Steer")
	r.See("“Survey the parsers”")
	r.Type("Leave out the generated parser")
	close(survey)
	still(r, "it to end", sending, func() bool { return !live(r, id, "Survey the parsers") })
	r.Keys("enter")
	r.See("no longer running in this session")
	r.See("“Survey the parsers”")
	if !r.Shows("Leave out the generated parser") {
		t.Fatalf("The form lost what was typed.\n%s", r.Text())
	}
	r.Shot("steer-late")
	r.Keys("esc")
	r.Gone("It reads this at its next step")

	// The other two end before the window hears of it, so Stop is still there to press.
	r.Keys("home", "down")
	r.See("kickoff: Count the skipped tests")
	r.Until("the command Stop", func() bool { return can(r, "Stop") })
	close(count)
	for end := time.Now().Add(time.Minute); live(r, id, "Count the skipped tests"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("The nested one did not end.")
		}
	}
	r.Press("x")
	r.See("Stop the subagent failed")
	r.See("This subagent ended already")
	r.Shot("stop-late")
}

// TestSubagentFails shows why a subagent failed.
func TestSubagentFails(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r, model := start(t, o)
			work(model, nil, nil)
			model.On("Break the build", harness.Say{Fail: 400})
			model.On("Try it", delegate(task{"goal": "Break the build"}, task{"goal": "List the open ends"}), harness.Say{Text: "They work on it."})
			say(r, "Try it")
			id := session(r)
			trees := ended(r, id, 1)
			loaded, err := agent(r).LoadTree(background(t), &agentv1.LoadTreeRequest{Path: trees[0].GetPath()})
			if err != nil {
				t.Fatal(err)
			}
			words := ""
			for _, s := range loaded.GetTree().GetSubagents() {
				words += s.GetFailureWords()
			}
			if words == "" {
				t.Fatalf("The server does not say why it failed: %v", loaded.GetTree())
			}
			r.Keys("alt+u")
			r.See("1 failed")
			_, why, _ := strings.Cut(words, " because ")
			r.See(strings.ToUpper(why[:1]) + why[1:20])
			r.Shot("failed-" + name)
			focused(r, "tree Subagents")
			r.Keys("home", "enter", "2")
			r.See("Status")
			r.Shot("failed-facts-" + name)

			// Its session is deleted, so there is nothing to open.
			failed := loaded.GetTree().GetSubagents()[slices.IndexFunc(loaded.GetTree().GetSubagents(), func(s *agentv1.Subagent) bool { return s.GetStatus() != "completed" })]
			tail := &agentv1.TailRequest{SessionId: id, SubagentId: failed.GetId()}
			child, err := agent(r).Tail(background(t), tail)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Delete(background(t), &sessionsv1.DeleteRequest{Id: child.GetChildSessionId()}); err != nil {
				t.Fatal(err)
			}
			do(r, "Open session")
			r.See("This subagent has no session")
		})
	}
}

// TestSavedElsewhere lists the subagents of every conversation, compares across them, opens the other conversation, and reads a tree that
// was deleted since.
func TestSavedElsewhere(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Prepare = nested(t)
			r, model := start(t, o)
			done := make(chan struct{})
			close(done)
			work(model, done, done)
			say(r, "Start the work")
			first := session(r)
			old := ended(r, first, 1)
			goTo(r, "")
			say(r, "Look once more")
			second := ""
			r.Until("the other conversation", func() bool {
				for _, s := range r.Root().Read(r.Link.Ongoing()) {
					if s.GetSessionId() != first {
						second = s.GetSessionId()
					}
				}
				return second != "" && r.Shows(second)
			})
			ended(r, second, 1)

			r.Keys("alt+u", "2")
			r.See("List the open ends")
			focused(r, "listbox Earlier replies")
			if r.Shows("Survey the parsers") {
				t.Fatalf("The list has the subagents of another conversation.\n%s", r.Text())
			}
			do(r, "Every conversation")
			r.See("another conversation")
			r.Shot("everywhere-" + name)
			r.Keys("home")
			do(r, "Compare")
			r.See("One is marked")
			r.Shot("marked-" + name)
			r.Keys("down")
			do(r, "Compare with the marked one")
			r.See("Two replies compared")
			r.See("Tool calls")
			r.Keys("esc")
			focused(r, "listbox Earlier replies")

			// Deleted since: opening it and comparing with it both say so.
			kept, err := os.ReadFile(old[0].GetPath())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(old[0].GetPath()); err != nil {
				t.Fatal(err)
			}
			r.Keys("end", "enter")
			r.See("No saved subagent tree exists")
			r.Shot("deleted-" + name)
			if err := os.WriteFile(old[0].GetPath(), kept, 0o600); err != nil {
				t.Fatal(err)
			}
			r.Keys("esc")
			r.See("another conversation")
			focused(r, "listbox Earlier replies")
			r.Keys("home")
			do(r, "Compare")
			r.Keys("end")
			if err := os.Remove(old[0].GetPath()); err != nil {
				t.Fatal(err)
			}
			do(r, "Compare with the marked one")
			r.See("No saved subagent tree exists")
			if err := os.WriteFile(old[0].GetPath(), kept, 0o600); err != nil {
				t.Fatal(err)
			}
			r.Keys("esc")
			r.See("another conversation")
			focused(r, "listbox Earlier replies")
			r.Keys("end")
			do(r, "Open that conversation")
			r.Until("the other conversation", func() bool { return r.Shows(first) })
		})
	}
}

// TestManySubagents filters a long tree.
func TestManySubagents(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r, model := start(t, o)
			hold := make(chan struct{})
			var tasks []any
			for _, what := range []string{"scanner", "parser", "printer", "linter", "loader", "cache", "index", "server", "client"} {
				tasks = append(tasks, task{"goal": "Review the " + what})
			}
			model.On("ASYNC DELEGATION", harness.Say{Text: "All done."})
			model.On("Review the", harness.Say{Until: hold, Text: "It is fine."})
			model.On("Start the review", delegate(tasks...), harness.Say{Text: "They work on it."})
			say(r, "Start the review")
			id := session(r)
			running(r, id, 9)
			r.Keys("alt+u")
			r.See("9 running")
			focused(r, "tree Subagents")
			r.Shot("many-" + name)
			r.Keys("/")
			r.Type("printer")
			r.Gone("Review the scanner")
			r.See("Review the printer")
			r.Shot("filtered-" + name)
			r.See("1 match")
			r.Keys("enter", "enter") // The first leaves the filter.
			r.See("Find in the transcript")
			r.See("kickoff: Review the printer")
			r.Keys("esc")
			r.See("Review the printer")
			close(hold)
			ended(r, id, 1)
		})
	}
}

// TestSubagentWaits has the model fail for a while, so the server has the subagent go on later by itself. Stopping it ends that.
func TestSubagentWaits(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Prepare = func(_ string, conn link.Conn) {
				set(t, conn, "agent.api_max_retries", "0")
				set(t, conn, "agent.auto_recovery_cycles", "0")
				set(t, conn, "delegation.auto_resume", "true")
			}
			j := &judge{down: "Fetch the index"}
			r, model := start(t, o, j.before)
			model.On("ASYNC DELEGATION", harness.Say{Text: "All done."})
			model.On("Fetch the index", harness.Say{Fail: 503})
			model.On("Try it", delegate(task{"goal": "Fetch the index"}), harness.Say{Text: "It works on it."})
			say(r, "Try it")
			id := session(r)
			still(r, "the subagent to wait", func() string { return fmt.Sprint(len(model.Asked()), " requests") }, func() bool { return len(subagents(r, id).GetWaiting()) == 1 })
			r.Keys("alt+u")
			r.See("waits to go on")
			r.See("Waiting to resume at")
			r.Shot("waits-" + name)
			focused(r, "tree Subagents")
			r.Keys("home")
			do(r, "Stop")
			r.Until("it to be given up", func() bool { return len(subagents(r, id).GetWaiting()) == 0 })
			r.See("The subagent does not go on")
			r.Gone("waits to go on")
			r.Shot("given-up-" + name)
		})
	}
}

// TestReplay opens what /replay names: the last reply, an older one, a file, and the lists.
func TestReplay(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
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

			for _, replay := range []struct{ line, shows, not, focus string }{
				{"/replay", "1 done", "Survey the parsers", "tree Subagents"},
				{"/replay 2", "3 done", "List the open ends", "tree Subagents"},
				{"/replay list", "3 subagents", "This conversation alone", "listbox Earlier replies"},
				{"/replay load " + trees[1].GetPath(), "3 done", "List the open ends", "tree Subagents"},
				{"/replay all", "This conversation alone", "Every conversation", "listbox Earlier replies"},
				{"/replay last", "1 done", "Survey the parsers", "tree Subagents"},
			} {
				say(r, replay.line)
				r.Until("what "+replay.line+" names", func() bool { return r.Shows(replay.shows) && !r.Shows(replay.not) && r.Focus() == replay.focus })
			}
			r.Shot("replay-" + name)

			// A subagent of it opens, and Esc comes back to the tree.
			r.Keys("enter")
			r.See("Find in the transcript")
			r.Keys("esc")
			r.Until("the tree", func() bool { return r.Focus() == "tree Subagents" && r.Shows("1 done") })
		})
	}
}

// TestSubagentWaitsForItsTurn holds the first subagent of two before its first word, and the server has the other wait for it. The one that
// waits can be read, and stopping it ends it before it starts.
func TestSubagentWaitsForItsTurn(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Prepare = func(_ string, conn link.Conn) {
				providers := providerv1connect.NewProviderServiceClient(conn)
				all, err := providers.List(background(t), &providerv1.ListRequest{})
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range all.GetProviders() {
					if _, err := providers.SetLimit(background(t), &providerv1.SetLimitRequest{Limit: &providerv1.Limit{Provider: p.GetName(), PromptCaching: new(true)}}); err != nil {
						t.Fatal(err)
					}
				}
				set(t, conn, "delegation.prefix_stagger_seconds", "60")
			}
			r, model := start(t, o)
			hold := make(chan struct{})
			model.On("ASYNC DELEGATION", harness.Say{Text: "All done."})
			model.On("Read the notes", harness.Say{Until: hold, Text: "They are short."})
			model.On("Sort the notes", harness.Say{Text: "Sorted."})
			model.On("Tidy up", delegate(task{"goal": "Read the notes"}, task{"goal": "Sort the notes"}), harness.Say{Text: "They work on it."})
			say(r, "Tidy up")
			id := session(r)
			still(r, "one to wait for its turn", sending, func() bool {
				for _, s := range subagents(r, id).GetSubagents() {
					if s.GetStatus() == "queued" && s.GetGoal() == "Sort the notes" {
						return len(subagents(r, id).GetSubagents()) == 2
					}
				}
				return false
			})
			r.Keys("alt+u")
			r.See("1 running, 1 queued")
			focused(r, "tree Subagents")
			r.Keys("end")
			r.Shot("queued-" + name)
			do(r, "Stop")
			still(r, "it to end", sending, func() bool { return !live(r, id, "Sort the notes") })
			r.See("1 running, 1 stopped")
			r.Shot("queued-stopped-" + name)
			close(hold)
			ended(r, id, 1)
			if asked(model, "Sort the notes") && status(r, id, "Sort the notes") == "completed" {
				t.Fatal("The one that was stopped ran.")
			}
		})
	}
}

// TestCost has the model tell what a token costs, so each subagent shows what it cost.
func TestCost(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}, "roomy": {Size: style.Size{W: 116, H: 40}}} {
		t.Run(name, func(t *testing.T) {
			o.Prepare = nested(t)
			j := &judge{price: "0.0001"}
			r, model := start(t, o, j.before)
			done := make(chan struct{})
			close(done)
			work(model, done, done)
			say(r, "Start the work")
			id := session(r)
			trees := ended(r, id, 1)
			loaded, err := agent(r).LoadTree(background(t), &agentv1.LoadTreeRequest{Path: trees[0].GetPath()})
			if err != nil {
				t.Fatal(err)
			}
			r.Keys("alt+u")
			r.See("3 done")
			for _, s := range loaded.GetTree().GetSubagents() {
				if s.GetCost() <= 0 {
					t.Fatalf("The server has no cost for %q: %v", s.GetGoal(), s)
				}
				r.See(fmt.Sprintf("$%.2f", s.GetCost()))
			}
			r.Shot("cost-" + name)
			focused(r, "tree Subagents")
			r.Keys("home", "enter", "2")
			r.See("Cost")
			r.Shot("cost-facts-" + name)
		})
	}
}

// TestManyReplies filters the earlier replies. What a key acts on is the one the filter leaves.
func TestManyReplies(t *testing.T) {
	r, model := start(t, harness.Options{Size: harness.Small})
	model.On("ASYNC DELEGATION", harness.Say{Text: "All done."})
	model.On("Review the", harness.Say{Text: "It is fine."})
	id := ""
	for i, what := range []string{"scanner", "parser", "printer", "linter", "loader", "cache", "index", "server"} {
		model.On("Go over "+what, delegate(task{"goal": "Review the " + what}), harness.Say{Text: "On it."})
		say(r, "Go over "+what)
		if i == 0 {
			id = session(r)
		}
		ended(r, id, i+1)
	}
	r.Keys("alt+u", "2")
	focused(r, "listbox Earlier replies")
	r.Keys("/")
	r.Type("printer")
	r.See("1 match")
	r.Gone("Review the server")
	r.Shot("replies-filtered")
	r.Keys("enter", "enter") // The first leaves the filter.
	r.See("Ended ")
	r.See("Review the printer")
}
