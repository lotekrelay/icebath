package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1/projectsv1connect"
	worktreesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1/worktreesv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
)

// tasksBusy fills a server with the work of a small team, and returns the repository it is in, a card that asks something and a conversation with a goal.
func tasksBusy(r *rig) (dir, asks, session string) {
	quietBoard(r)
	set(r, "tools.worktrees.fetch_base", "false")
	for _, name := range []string{"research", "ops"} {
		// The server takes every folder there for a profile.
		if err := os.MkdirAll(filepath.Join(r.Dir, "profiles", name), 0o700); err != nil {
			r.t.Fatal(err)
		}
	}
	k := kanban(r)
	card := func(title, assignee string, priority int32, more *kanbanv1.SaveRequest) string {
		if more == nil {
			more = &kanbanv1.SaveRequest{}
		}
		more.Title, more.Assignee, more.Priority = &title, assignee, &priority
		return addCard(r, more).GetId()
	}
	move := func(id string, request *kanbanv1.MoveRequest) {
		request.Id = id
		ask(r, k.Move, request)
	}
	card("Users ask for a dark invoice theme", "", 1, &kanbanv1.SaveRequest{Triage: true})
	card("Is the 2 MB upload limit still needed?", "", 2, &kanbanv1.SaveRequest{Triage: true})
	retry := card("Turn the retry budget into a setting", "default", 4, &kanbanv1.SaveRequest{Body: text("Read it from `config.yaml`. Keep the default at three tries.")})
	card("Rewrite the onboarding emails in plain words", "default", 2, &kanbanv1.SaveRequest{Parents: []string{retry}})
	card("Write the Q1 incident summary", "research", 1, &kanbanv1.SaveRequest{Parents: []string{retry}})
	card("Backfill workspace_id on audit_events", "default", 3, nil)
	card("Port the invoice footer to Typst", "", 2, nil)
	wakes := time.Now().Add(40 * time.Hour)
	move(card("Rotate the staging certificates", "ops", 3, nil), &kanbanv1.MoveRequest{Verb: "schedule", Until: timestamppb.New(wakes)})
	ask(r, k.Claim, &kanbanv1.ClaimRequest{Id: card("Stop the relay leaking sockets on reconnect", "default", 4, nil), Author: "sam"})
	asks = card("Move CI to the arm64 runners", "ops", 4, &kanbanv1.SaveRequest{Body: text("Build and test on `linux/arm64`. Keep the amd64 job for release images only. The whole run must stay under six minutes.")})
	card("Cut the release build to 4 minutes", "ops", 2, &kanbanv1.SaveRequest{Parents: []string{asks}})
	move(asks, &kanbanv1.MoveRequest{Verb: "block", Kind: "needs_input", Reason: "Which AWS account pays for the runners? I can reach two."})
	move(card("Turn on SSO for the admin app", "default", 3, nil), &kanbanv1.MoveRequest{Verb: "block", Kind: "capability", Reason: "Nobody here can sign in to the identity provider."})
	move(card("Fix the flaky scheduler test", "default", 3, nil), &kanbanv1.MoveRequest{Verb: "request-review", Reason: "Passed 200 runs in a row", Reviewer: "research"})
	for _, done := range []string{"Shrink the Docker image to 48 MB", "Teach the demo page dark mode", "Upgrade to Go 1.27"} {
		move(card(done, "ops", 2, nil), &kanbanv1.MoveRequest{Verb: "complete", Result: "Merged, and running in staging."})
	}
	ask(r, k.SaveBoard, &kanbanv1.SaveBoardRequest{Slug: "harborline", Create: true, Name: text("harborline"), Description: text("The invoice service")})

	dir = repository(r, "harborline", map[string]string{"main.go": "package main\n", "go.mod": "module harborline\n\ngo 1.27\n", ".icebath/environment.json": recipe("echo all 12 tests passed")})
	projects := projectsv1connect.NewProjectServiceClient(r.Conn)
	ask(r, projects.Create, &projectsv1.CreateRequest{Name: "harborline", Description: "The invoice service", Folders: []string{dir}, Board: "harborline", Use: true})
	trees := worktreesv1connect.NewWorktreeServiceClient(r.Conn)
	for _, name := range []string{"ci-arm64", "invoice-footer"} {
		ask(r, trees.Create, &worktreesv1.CreateRequest{Directory: dir, Name: name})
	}
	created := ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Create, &sessionsv1.CreateRequest{Directory: dir, Title: "The invoice footer"})
	session = created.GetSession().GetId()
	agent := agentv1connect.NewAgentServiceClient(r.Conn)
	ask(r, agent.Send, &agentv1.SendRequest{SessionId: session, Text: "Look at the footer."})
	ask(r, agent.SetGoal, &agentv1.SetGoalRequest{SessionId: session, Text: "The footer is on every invoice, with the tax number\nverify: go test ./..."})
	ask(r, agent.PauseGoal, &agentv1.PauseGoalRequest{SessionId: session})
	ask(r, agent.AddGate, &agentv1.AddGateRequest{SessionId: session, Command: "go test ./..."})
	ask(r, agent.AddSubgoal, &agentv1.AddSubgoalRequest{SessionId: session, Text: "The total stays on the first page"})
	return dir, asks, session
}

// TestTasksLook draws every page and view of the Tasks place in the dark, in the light and on a phone, and looks for what is wrong with each.
func TestTasksLook(t *testing.T) {
	for _, as := range []struct {
		name string
		options
	}{{"dark", options{}}, {"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(as.name, func(t *testing.T) {
			m := newModel(t)
			var dir, asks, session string
			as.Path = "board"
			as.Prepare = func(r *rig) { m.Connect(t, r.Conn); dir, asks, session = tasksBusy(r) }
			r := open(t, as.options)
			r.Allow("404") // A card nobody worked has no log yet, and the server says so.
			r.Until("the cards", `document.querySelector('.card')`)
			r.Press("Escape")
			for _, page := range []struct{ name, path, ready string }{
				{"board", "board", `document.querySelector('.card')`},
				{"card", "board/" + asks, `document.querySelector('.carddrawer .ask') && document.querySelector('.carddrawer .log')`},
				{"card-attempts", "board/" + asks + "?tab=attempts", `document.querySelector('.attempt')`},
				{"card-files", "board/" + asks + "?tab=files", `document.querySelector('.addfile')`},
				{"card-worker", "board/" + asks + "?tab=worker", `document.querySelector('.carddrawer').innerText.includes('What the worker is told')`},
				{"card-follow", "board/" + asks + "?tab=tell", `document.querySelector('.carddrawer').innerText.includes('Add one')`},
				{"workers", "board?view=workers", `document.querySelectorAll('.page:not([hidden]) .grid tbody tr[data-row]').length > 2`},
				{"warnings", "board?view=warnings", `document.querySelector('.page:not([hidden]) .deskmain > .scroll')`},
				{"activity", "board?view=activity", `document.querySelectorAll('.page:not([hidden]) .log.broad > div').length > 5`},
				{"planning", "board?view=planning", `document.querySelector('.page:not([hidden]) .switches')`},
				{"upkeep", "board?view=upkeep", `document.querySelector('.page:not([hidden]) .facts')`},
				{"boards", "board?view=boards", `document.querySelectorAll('.page:not([hidden]) .srv').length === 2`},
				{"board-settings", "board?view=settings", `document.querySelectorAll('.page:not([hidden]) .set').length > 5`},
				{"projects", "projects", `document.querySelector('.page:not([hidden]) .folder .kv')`},
				{"projects-check", "projects?part=check", `document.querySelector('.page:not([hidden]) .phases')`},
				{"projects-talks", "projects?part=talks", `document.querySelector('.page:not([hidden]) .tabbody .line')?.innerText.includes('The invoice footer')`},
				{"projects-boards", "projects?part=boards", `document.querySelector('.page:not([hidden]) .line')`},
				{"worktrees", "worktrees?folder=" + dir, `document.querySelectorAll('.page:not([hidden]) .srv').length === 2 && document.querySelector('.page:not([hidden]) .d .st.ok, .page:not([hidden]) .d .st.warn')`},
				{"worktrees-branches", "worktrees?tab=branches&folder=" + dir, `document.querySelectorAll('.page:not([hidden]) .grid tbody tr[data-row]').length > 1`},
				{"worktrees-elsewhere", "worktrees?tab=elsewhere&folder=" + dir, `document.querySelector('.page:not([hidden]) .names li')`},
				{"worktrees-talks", "worktrees?tab=talks&session=" + session, `document.querySelector('.page:not([hidden]) .pickone')`},
				{"goals-settings", "goals?tab=settings", `document.querySelector('.page:not([hidden]) .set[data-key="agent.goals.max_turns"]') && document.querySelectorAll('.page:not([hidden]) .set').length > 1`},
				{"goals", "goals", `document.querySelector('.page:not([hidden]) .addgate')`},
			} {
				r.Visit(page.path)
				r.Until(page.name, page.ready+` && !document.querySelector('.page:not([hidden]) .skel')`)
				r.Shot("look-" + as.name + "-" + page.name)
				var wrong, far []string
				r.Eval(faults, &wrong)
				r.Eval(unreached, &far)
				if len(wrong) > 0 {
					t.Errorf("%s:\n  %s", page.name, strings.Join(wrong, "\n  "))
				}
				if len(far) > 0 {
					t.Errorf("%s: the keyboard does not reach\n  %s", page.name, strings.Join(far, "\n  "))
				}
			}
			if as.Phone {
				phoneBoard(t, r, asks)
			}
		})
	}
}

// phoneBoard works the board on a phone, where one column shows at a time.
func phoneBoard(t *testing.T, r *rig, asks string) {
	r.Visit("board")
	r.Until("one column", `document.querySelectorAll('.board .col').length === 1 && document.querySelector('.colstrip').checkVisibility()`)
	r.onCard("Is the 2 MB upload limit still needed?")
	r.Press("ArrowRight")
	r.Until("the next column", `document.querySelector('.board .col').dataset.col === 'todo' && document.activeElement.matches('.card')`)
	r.Visit("board?column=ready")
	r.onCard("Port the invoice footer to Typst")
	r.Press("Space", "ArrowRight")
	r.Until("the column it goes to", `document.querySelector('.board .col').dataset.col === 'blocked' && document.querySelector('.slot')`)
	r.Press("Enter")
	r.Until("the question of the move", inDialog)
	r.Shot("phone-move")
	r.Reach("Move it")
	r.Press("Enter")
	r.Eventually("the moved card", func() bool { return cardOf(r, "Port the invoice footer to Typst").GetStatus() == "blocked" })
	r.Visit("board/" + asks)
	r.Until("the question", `document.activeElement.getAttribute('aria-label') === 'Your answer'`)
	r.Type("The staging one")
	time.Sleep(700 * time.Millisecond) // A question that just came takes no answer yet.
	r.Press("Enter")
	r.Eventually("the answer", func() bool { return whole(r, asks).GetTask().GetStatus() == "ready" })
}
