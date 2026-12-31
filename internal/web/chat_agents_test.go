package web

import (
	"strings"
	"testing"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
)

// agentsSide is the open panel of the conversation.
const agentsSide = `document.querySelector('.page:not([hidden]) section.panel')`

func agentsGoal(r *rig, session string) *agentv1.Goal {
	return ask(r, r.agent().Controls, &agentv1.ControlsRequest{SessionId: session}).GetControl().GetGoal()
}

// TestChatAgentsWork opens the subagents while two of them work, steers one, stops the other and reads them again once the reply is over.
func TestChatAgentsWork(t *testing.T) {
	m := newModel(t)
	survey, count := make(chan struct{}), make(chan struct{})
	tasks := []any{map[string]any{"goal": "Survey the gateway", "context": "The repository"}, map[string]any{"goal": "Count the tests", "context": "The repository"}}
	m.On("Look into both", say{Tool: "delegate_task", Args: map[string]any{"tasks": tasks}}, say{Text: "Both came back."})
	m.On("Now one alone", say{Tool: "delegate_task", Args: map[string]any{"tasks": []any{map[string]any{"goal": "Name the owner", "context": "The repository"}}}}, say{Text: "It came back."})
	m.On("Name the owner", say{Text: "It is Ada."})
	m.On("Survey the gateway", say{Until: survey, Tool: "terminal", Args: map[string]any{"command": "echo surveyed"}}, say{Text: "The gateway has one reader."})
	m.On("timers too", say{Text: "The gateway has one reader."})
	m.On("Count the tests", say{Until: count, Text: "There are nine."})
	r := talk(t, m, options{Prepare: func(r *rig) {
		ask(r, approvalsv1connect.NewApprovalsServiceClient(r.Conn).Mode, &approvalsv1.ModeRequest{Mode: "off"})
	}})
	r.Say("Look into both")
	session := r.Session()
	r.Eventually("two running subagents", func() bool {
		n := 0
		for _, a := range ask(r, r.agent().Subagents, &agentv1.SubagentsRequest{SessionId: session}).GetSubagents() {
			if a.GetStatus() == "running" {
				n++
			}
		}
		return n == 2
	})
	r.Press("Alt+U")
	r.Until("both in the panel", agentsSide+`?.querySelectorAll('.agents .agent').length === 2`)
	r.See("2 working")
	r.Shot("agents-working")
	// No new ones, and then new ones again.
	r.Reach("New subagents may start")
	r.Press("Space")
	r.Eventually("the pause", func() bool {
		return ask(r, r.agent().Subagents, &agentv1.SubagentsRequest{SessionId: session}).GetPaused()
	})
	r.Until("the switch to follow", agentsSide+`.querySelector('[role=switch]').getAttribute('aria-checked') === 'false'`)
	r.Press("Space")
	r.Eventually("the end of the pause", func() bool {
		return !ask(r, r.agent().Subagents, &agentv1.SubagentsRequest{SessionId: session}).GetPaused()
	})
	r.Eval(`[...`+agentsSide+`.querySelectorAll('.agent')].find(e => e.innerText.includes('Survey')).focus()`, nil)
	r.Press("Enter")
	r.Reach("Steer it")
	r.Press("Enter")
	r.Until("the field", `document.activeElement?.tagName === 'TEXTAREA' && document.activeElement !== `+message)
	r.Type("Look at the timers too")
	r.Shot("steer")
	r.Reach("Send")
	r.Press("Enter")
	r.See("It reads this at its next step.")
	close(survey)
	r.Eventually("the instruction at the subagent", func() bool {
		return strings.Contains(strings.Join(append(m.Asked(), m.Told()...), "\n"), "Look at the timers too")
	})
	r.See("The gateway has one reader.")
	r.Shot("agent-done")
	r.Reach("All subagents")
	r.Press("Enter")
	r.Until("the list", agentsSide+`.querySelectorAll('.agents .agent').length === 2`)
	r.Eval(`[...`+agentsSide+`.querySelectorAll('.agent')].find(e => e.innerText.includes('Count')).focus()`, nil)
	r.Press("Enter")
	r.Reach("Stop it")
	r.Press("Enter")
	r.See("The subagent stops at its next step")
	r.Within(time.Minute, "the reply", `document.body.innerText.includes('Both came back.')`)
	r.Idle(session)
	r.Eventually("the saved reply", func() bool {
		return len(ask(r, r.agent().Trees, &agentv1.TreesRequest{SessionId: session}).GetTrees()) == 1
	})
	close(count)
	r.Press("Escape")
	r.Say("Now one alone")
	r.Eventually("the second saved reply", func() bool {
		return len(ask(r, r.agent().Trees, &agentv1.TreesRequest{SessionId: session}).GetTrees()) == 2
	})
	r.Idle(session)
	r.Type("/replay")
	r.Press("Enter")
	r.Until("the saved subagents", agentsSide+`?.querySelectorAll('.agent').length === 1 && `+agentsSide+`.innerText.includes('Name the owner')`)
	r.Reach("All subagents")
	r.Press("Enter")
	r.Until("both replies", agentsSide+`.querySelectorAll('.saved-one').length === 2`)
	r.Shot("agents-earlier")
	r.Reach("Compare")
	r.Press("Enter")
	r.Reach("With this")
	r.Press("Enter")
	r.Until("the measures", agentsSide+`.querySelectorAll('tbody tr').length >= 4`)
	r.Shot("agents-compare")
}

// TestChatAgentsGoal starts a conversation with a goal, gives it a criterion and a check, pauses it, takes the parts off again and clears it.
func TestChatAgentsGoal(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	defer close(hold)
	m.On("Every test", say{Text: "I begin with the first one.", Until: hold})
	r := talk(t, m, options{})
	r.Visit("chat?panel=goal")
	r.Reach("Set a goal")
	r.Press("Enter")
	r.Reach("What the agent achieves")
	r.Type("Every test passes twice")
	r.Shot("goal-form")
	r.Reach("Set the goal")
	r.Press("Enter")
	session := r.Session()
	r.Eventually("the goal", func() bool { return agentsGoal(r, session).GetText() == "Every test passes twice" })
	r.Reach("Pause")
	r.Press("Enter")
	r.Eventually("the pause", func() bool { return agentsGoal(r, session).GetStatus() == "paused" })
	r.Reach("Add a criterion")
	r.Press("Enter")
	r.Reach("What else has to be true")
	r.Type("The docs say so")
	r.Press("Enter")
	r.Eventually("the criterion", func() bool {
		g := agentsGoal(r, session).GetSubgoals()
		return len(g) == 1 && g[0] == "The docs say so"
	})
	r.See("1. The docs say so")
	r.Reach("Add a check")
	r.Press("Enter")
	r.Reach("Command")
	r.Type("go vet ./...")
	r.Press("Enter")
	r.Eventually("the check", func() bool {
		g := agentsGoal(r, session).GetGates()
		return len(g) == 1 && g[0].GetCommand() == "go vet ./..."
	})
	r.See("has not run yet")
	r.Reach("Add a term")
	r.Press("Enter")
	r.Reach("Term")
	r.Type("go test ./... passes")
	r.Press("Enter")
	r.Eventually("the term beside everything else", func() bool {
		g := agentsGoal(r, session)
		return len(g.GetContract()) == 1 && strings.Contains(g.GetContract()[0].GetText(), "go test") && len(g.GetSubgoals()) == 1 && len(g.GetGates()) == 1
	})
	r.Until("the term", agentsSide+`.innerText.includes('go test ./... passes')`)
	r.Shot("goal")
	r.Reach("Remove the term")
	r.Press("Enter")
	r.See("The goal starts again without it")
	r.Reach("Remove it")
	r.Press("Enter")
	r.Eventually("the goal without the term, with its criterion and its check", func() bool {
		g := agentsGoal(r, session)
		return len(g.GetContract()) == 0 && len(g.GetSubgoals()) == 1 && len(g.GetGates()) == 1
	})
	r.Until("the check in the panel", agentsSide+`.innerText.includes('go vet ./...')`)
	r.Reach("Remove the check")
	r.Press("Enter")
	r.Eventually("no check", func() bool { return len(agentsGoal(r, session).GetGates()) == 0 })
	r.Press("Escape")
	r.Shot("goal-block")
	r.Type("/goal")
	r.Press("Enter")
	r.Reach("Clear it")
	r.Press("Enter")
	r.See("ends here, with its terms")
	r.Reach("Clear it")
	r.Press("Enter")
	r.Eventually("no goal", func() bool { g := agentsGoal(r, session); return g == nil || g.GetStatus() == "cleared" })
	r.See("No goal is set")
}
