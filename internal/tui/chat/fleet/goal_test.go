package fleet_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

func controls(r *harness.Rig, id string) *agentv1.SessionControl {
	r.T.Helper()
	got, err := agent(r).Controls(background(r.T), &agentv1.ControlsRequest{SessionId: id})
	if err != nil {
		r.T.Fatal(err)
	}
	return got.GetControl()
}

// goalIs waits until the server's goal is as ok wants it.
func goalIs(r *harness.Rig, id, what string, ok func(*agentv1.Goal) bool) {
	r.T.Helper()
	r.Until(what, func() bool { return ok(controls(r, id).GetGoal()) })
}

// goalComes is goalIs for a goal the server works on by itself, turn by turn.
func goalComes(r *harness.Rig, id, what string, ok func(*agentv1.Goal) bool) {
	r.T.Helper()
	still(r, what, func() string {
		g := controls(r, id).GetGoal()
		tried := int32(0)
		for _, gate := range g.GetGates() {
			tried += gate.GetAttempts()
		}
		return fmt.Sprintf("%d turns and %d attempts, %s", g.GetTurnsUsed(), tried, g.GetLastVerdict())
	}, func() bool { return ok(controls(r, id).GetGoal()) })
}

func gates(g *agentv1.Goal) []string {
	var all []string
	for _, gate := range g.GetGates() {
		all = append(all, gate.GetCommand())
	}
	return all
}

func terms(g *agentv1.Goal) []string {
	var all []string
	for _, term := range g.GetContract() {
		all = append(all, term.GetTitle()+"="+term.GetText())
	}
	return all
}

// confirm answers the question that is open.
func confirm(r *harness.Rig, title string) {
	r.T.Helper()
	r.See(title)
	r.Keys("left", "enter") // The answer that changes nothing has the keyboard first.
	r.Gone(title)
}

func TestGoal(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			project := t.TempDir() // The conversation works in the folder the window was started in.
			if err := os.WriteFile(filepath.Join(project, "parser.txt"), []byte("One parser.\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Chdir(project)
			r, model := start(t, o)
			hold := make(chan struct{})
			model.On("Ship the parser", harness.Say{Until: hold, Text: "I begin."})
			r.Keys("f6")
			r.See("No goal")
			r.Shot("goal-none-" + name)

			// The goal starts the conversation. Its line about proof becomes a term.
			do(r, "Set a goal")
			r.See("What the agent achieves")
			r.Type("Ship the parser")
			r.Keys("enter")
			r.Type("verify: go test ./...")
			r.Shot("goal-form-" + name)
			r.Keys("ctrl+enter")
			id := session(r)
			goalIs(r, id, "the goal", func(g *agentv1.Goal) bool {
				return g.GetText() == "Ship the parser" && slices.Equal(terms(g), []string{"Verification=go test ./..."}) && g.GetStatus() == "active"
			})
			r.Gone("What the agent achieves")
			r.See("of 20 turns used")
			focused(r, "listbox Goal and repeats")

			// Criteria.
			for _, text := range []string{"The README names it", "The changelog has a line", "Nothing is skipped"} {
				do(r, "Add criterion")
				r.See("The goal is reached only once this is met too.")
				r.Type(text)
				r.Keys("enter")
				goalIs(r, id, "the criterion "+text, func(g *agentv1.Goal) bool { return slices.Contains(g.GetSubgoals(), text) })
				r.Gone("The goal is reached only once this is met too.")
			}

			// A check that freezes a file that is not there is refused, and the form keeps what was typed.
			do(r, "Add check")
			r.Type("true")
			r.Keys("tab")
			r.Type("missing.txt")
			r.TabTo("button", "Add")
			r.Keys("enter")
			r.Until("the refusal", func() bool { return strings.Count(r.Text(), "missing.txt") > 1 })
			r.Shot("check-refused-" + name)
			if got := gates(controls(r, id).GetGoal()); len(got) > 0 {
				t.Fatalf("The refused check was added: %v", got)
			}
			r.Keys("esc")
			r.Gone("The command runs in the folder")
			for _, check := range []struct{ command, freeze string }{{"true", "parser.txt"}, {"false", ""}} {
				do(r, "Add check")
				r.See("The command runs in the folder")
				r.Type(check.command)
				r.Keys("tab")
				r.Type(check.freeze)
				r.TabTo("button", "Add")
				r.Keys("enter")
				goalIs(r, id, "the check "+check.command, func(g *agentv1.Goal) bool { return slices.Contains(gates(g), check.command) })
				r.Gone("The command runs in the folder")
			}
			for _, gate := range controls(r, id).GetGoal().GetGates() {
				if gate.GetCommand() == "true" && !slices.Equal(gate.GetFrozen(), []string{"parser.txt"}) {
					t.Fatalf("The check freezes %v.", gate.GetFrozen())
				}
			}
			r.Shot("goal-" + name)

			// The second criterion goes, and the others stay.
			r.Keys("home", "down", "down", "down")
			do(r, "Remove")
			goalIs(r, id, "the second criterion to go", func(g *agentv1.Goal) bool {
				return slices.Equal(g.GetSubgoals(), []string{"The README names it", "Nothing is skipped"})
			})

			// Another term, and then the first one goes while everything else stays.
			do(r, "Add term")
			r.See("Kind")
			r.Keys("down")
			r.See("What must not change")
			r.Shot("term-" + name)
			r.Keys("down", "enter", "tab")
			r.Type("The public API stays")
			r.Keys("enter")
			goalIs(r, id, "the second term", func(g *agentv1.Goal) bool {
				return slices.Equal(terms(g), []string{"Verification=go test ./...", "Constraints=The public API stays"}) && len(g.GetSubgoals()) == 2
			})
			r.Gone("The goal starts again with this term")
			r.Keys("home", "down")
			do(r, "Remove")
			confirm(r, "Remove the term “Verification”?")
			goalIs(r, id, "the first term to go", func(g *agentv1.Goal) bool {
				return slices.Equal(terms(g), []string{"Constraints=The public API stays"}) && len(g.GetSubgoals()) == 2 && len(g.GetGates()) == 2 && g.GetStatus() == "active"
			})

			// All criteria, one check, and then every check.
			r.Until("the row of the first criterion", func() bool { return r.Shows("1. The README names it") })
			r.Keys("home", "down", "down")
			do(r, "Remove all")
			confirm(r, "Remove every criterion?")
			goalIs(r, id, "no criteria", func(g *agentv1.Goal) bool { return len(g.GetSubgoals()) == 0 })
			r.Gone("The README names it")
			r.Keys("home", "down", "down")
			do(r, "Remove")
			goalIs(r, id, "one check", func(g *agentv1.Goal) bool { return len(g.GetGates()) == 1 })
			r.Until("the row to go", func() bool { return r.Shows("true") != r.Shows("false") })
			r.Keys("home", "down", "down")
			do(r, "Remove all")
			confirm(r, "Remove every check?")
			goalIs(r, id, "no checks", func(g *agentv1.Goal) bool { return len(g.GetGates()) == 0 })

			// Pausing, and going on with all turns.
			r.Keys("home")
			do(r, "Pause")
			goalIs(r, id, "the pause", func(g *agentv1.Goal) bool { return g.GetStatus() == "paused" })
			r.See("Paused because you paused it.")
			r.Shot("goal-paused-" + name)
			do(r, fmt.Sprintf("Resume with %d turns", controls(r, id).GetGoal().GetMaxTurns()))
			goalIs(r, id, "the goal to go on", func(g *agentv1.Goal) bool { return g.GetStatus() == "active" && g.GetTurnsUsed() == 0 })

			// Waiting for a process, and going on without it.
			own := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn())
			if _, err := own.Command(background(t), &agentv1.CommandRequest{SessionId: id, Line: fmt.Sprintf("/goal wait %d the build runs", os.Getpid())}); err != nil {
				t.Fatal(err)
			}
			r.See(fmt.Sprintf("Waits for the process %d to end: the build", os.Getpid()))
			r.Shot("goal-waits-" + name)
			r.Keys("home")
			do(r, "Go on now")
			r.Until("the wait to end", func() bool { return controls(r, id).GetWait() == nil })
			r.Gone("Waits for the process")

			// Another goal in its place.
			do(r, "New goal")
			r.See("It takes the place of")
			r.Type("Ship the parser and the printer")
			r.Keys("ctrl+enter")
			goalIs(r, id, "the other goal", func(g *agentv1.Goal) bool {
				return g.GetText() == "Ship the parser and the printer" && len(terms(g)) == 1
			})
			r.Gone("It takes the place of")

			r.See("Ship the parser and the printer")
			r.Keys("home")
			do(r, "Clear")
			confirm(r, "Clear this goal?")
			goalIs(r, id, "no goal", func(g *agentv1.Goal) bool { return g == nil })
			r.See("No goal")
			close(hold)
		})
	}
}

// TestGoalIsJudged lets the goal run. The scripted judge gives no verdict, so the server goes on until it pauses the goal and says why.
func TestGoalIsJudged(t *testing.T) {
	r, model := start(t, harness.Options{})
	model.On("Tidy the notes", harness.Say{Text: "I did some of it."})
	r.Keys("f6")
	do(r, "Set a goal")
	r.Type("Tidy the notes")
	r.Keys("ctrl+enter")
	id := session(r)
	goalComes(r, id, "the server to pause it", func(g *agentv1.Goal) bool { return g.GetStatus() == "paused" && g.GetTurnsUsed() > 0 })
	goal := controls(r, id).GetGoal()
	r.See(fmt.Sprintf("%d of %d turns used", goal.GetTurnsUsed(), goal.GetMaxTurns()))
	r.See("Last verdict: not reached yet.")
	r.Shot("goal-judged")
}

func automation(r *harness.Rig, id, kind string) *agentv1.Automation {
	for _, a := range controls(r, id).GetAutomations() {
		if a.GetKind() == kind {
			return a
		}
	}
	return nil
}

func TestAutomations(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r, _ := start(t, o)
			say(r, "Hello there")
			id := session(r)
			own := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn())
			for _, line := range []string{"/loop 10m Look at the build --later --times 5", "/heartbeat every 30m Say how it goes"} {
				if _, err := own.Command(background(t), &agentv1.CommandRequest{SessionId: id, Line: line}); err != nil {
					t.Fatal(err)
				}
			}
			r.Keys("f6")
			r.See("Loop: Look at the build")
			r.See("Heartbeat: Say how it goes")
			r.See("0 runs of 5")
			focused(r, "listbox Goal and repeats")
			r.Shot("repeats-" + name)

			// The controls change while the question is open, so the answer is about what the person no longer sees. It is refused, and the
			// panel reads them again.
			r.Keys("home")
			do(r, "Remove")
			r.See("Remove this loop?")
			if _, err := own.Control(background(t), &agentv1.ControlRequest{SessionId: id, Action: "heartbeat.pause"}); err != nil {
				t.Fatal(err)
			}
			confirm(r, "Remove this loop?")
			r.See("What repeats here changed")
			if automation(r, id, "loop").GetStatus() != "active" {
				t.Fatal("The refused action went through.")
			}
			r.Shot("stale-" + name)

			does := func(label, what string, ok func(*agentv1.Automation) bool, shows string) {
				t.Helper()
				do(r, label)
				r.Until(what, func() bool { return ok(automation(r, id, "loop")) })
				r.See(shows)
			}
			is := func(status string) func(*agentv1.Automation) bool {
				return func(a *agentv1.Automation) bool { return a.GetStatus() == status }
			}
			does("Pause", "the loop to pause", is("paused"), "Resume")
			does("Resume", "the loop to go on", is("active"), "Next run in")
			does("Stop", "the loop to stop", is("done"), "Stopped")
			do(r, "Remove")
			confirm(r, "Remove this loop?")
			r.Until("the loop to go", func() bool { return automation(r, id, "loop") == nil && automation(r, id, "heartbeat") != nil })
			r.Gone("Loop: Look at the build")

			// Another one starts from the message field.
			do(r, "Repeat a prompt")
			r.Until("the message field", func() bool { return r.Focus() == "textbox Message" && r.Shows("/loop") })
		})
	}
}

// TestGoalPanelKeepsTheKeyboard opens the panel while the first message is on its way. The conversation gets its session, and then
// something to show, behind the empty panel, and whatever takes its place has the keyboard.
func TestGoalPanelKeepsTheKeyboard(t *testing.T) {
	for _, wait := range []int{0, 1, 2, 4, 8, 16} {
		t.Run(fmt.Sprint(wait), func(t *testing.T) {
			r, _ := start(t, harness.Options{Size: harness.Small})
			say(r, "Hello there")
			for range wait {
				r.Advance(50 * time.Millisecond)
				time.Sleep(20 * time.Millisecond)
			}
			r.Keys("f6")
			id := session(r)
			line(t, agentv1connect.NewAgentServiceClient(r.Link.Client().Conn()), id, "/loop 10m Look at the build --later --times 5")
			r.See("Loop: Look at the build")
			focused(r, "listbox Goal and repeats")
		})
	}
}
