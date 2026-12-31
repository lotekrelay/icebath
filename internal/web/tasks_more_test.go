package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// tasksTalk starts a conversation in a folder from the terminal and returns its ID once the reply is there.
func tasksTalk(r *rig, title, dir string) string {
	r.t.Helper()
	sessions := sessionsv1connect.NewSessionServiceClient(r.Conn)
	id := ask(r, sessions.Create, &sessionsv1.CreateRequest{Title: title, Directory: dir}).GetSession().GetId()
	ask(r, agentv1connect.NewAgentServiceClient(r.Conn).Send, &agentv1.SendRequest{SessionId: id, Text: "Hello"})
	r.Eventually("the reply", func() bool {
		return ask(r, sessions.Get, &sessionsv1.GetRequest{Id: id}).GetSession().GetMessages() >= 2
	})
	return id
}

// yes answers the question that is open with the button that begins with text.
func (r *rig) yes(text string) {
	r.t.Helper()
	r.Until("the question", inDialog)
	r.ReachBack(text)
	r.Press("Enter")
	r.Until("the question gone", `!`+inDialog)
}

func TestProjectParts(t *testing.T) {
	m := newModel(t)
	var one, two, session, id string
	client := func(r *rig) projectsv1connect.ProjectServiceClient {
		return projectsv1connect.NewProjectServiceClient(r.Conn)
	}
	r := open(t, options{Path: "projects", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		quietBoard(r)
		one, two = repository(r, "one", map[string]string{"go.mod": "module one\n"}), repository(r, "two", map[string]string{"a": "a"})
		session = tasksTalk(r, "The parser", two)
		id = ask(r, client(r).Create, &projectsv1.CreateRequest{Name: "Harbor", Folders: []string{one}}).GetProject()
	}})
	list := func() *projectsv1.ListResponse {
		return ask(r, client(r).List, &projectsv1.ListRequest{Archived: true, Session: session})
	}
	project := func() *projectsv1.Project {
		for _, p := range list().GetProjects() {
			if p.GetId() == id {
				return p
			}
		}
		return nil
	}
	r.Press("Escape")
	r.Visit("projects/" + id)
	r.Until("the project", `document.querySelector('.dh h2')?.innerText === 'Harbor' && document.querySelector('.folder')`)
	r.Reach("Name its role")
	r.Reach("Folder")
	r.Type(two)
	r.Reach("Its role")
	r.Type("api")
	r.Press("Enter")
	r.Eventually("the second folder", func() bool { return len(project().GetFolders()) == 2 && project().GetFolders()[1].GetLabel() == "api" })
	r.Until("both folders", `document.querySelectorAll('.folder').length === 2`)
	r.ReachBack("Make it the main one")
	r.Press("Enter")
	r.Eventually("the other main folder", func() bool { return project().GetFolders()[0].GetPath() == two })
	r.ReachBack("Name its role")
	r.Press("Enter")
	r.Until("the role", inDialog+` && document.activeElement.matches('input')`)
	r.Clear()
	r.Type("web")
	r.Press("Enter")
	r.Eventually("the role", func() bool {
		return project().GetFolders()[0].GetLabel() == "web" || project().GetFolders()[1].GetLabel() == "web"
	})
	r.Until("the dialog gone", `!`+inDialog)
	r.ReachBack("Take " + one + " out")
	r.Press("Enter")
	r.yes("Take it out")
	r.Eventually("one folder", func() bool { return len(project().GetFolders()) == 1 })
	r.Press("u")
	r.Eventually("the default project", func() bool { return list().GetActive() == id })

	r.Visit("projects/" + id + "?part=boards")
	r.Reach("Give it to this project")
	r.Press("Enter")
	r.Eventually("the board of the project", func() bool { return strings.Contains(strings.Join(project().GetBoards(), " "), "default") })

	// The conversation moves into the main folder of another project.
	other := ask(r, client(r).Create, &projectsv1.CreateRequest{Name: "Other", Folders: []string{one}}).GetProject()
	r.Visit("projects/" + other + "?part=talks")
	r.Until("the conversations to choose", `[...document.querySelectorAll('.pickone option')].some(o => o.text.includes('The parser'))`)
	r.choose("Conversation", "The parser")
	r.Until("that it may be moved", `!document.querySelector('.tabbody .btn[type=submit]').disabled`)
	r.Reach("Move it here")
	r.Press("Enter")
	r.Eventually("the conversation in its folder", func() bool { return list().GetFolder() == one })

	r.openMenu("More", "Whose folder is it?")
	r.Until("the field", inDialog+` && document.activeElement.matches('input')`)
	r.Type(one)
	r.Press("Enter")
	r.Until("the owner", inDialog+`?.querySelector('.kv')?.innerText.includes('Other')`)
	r.Press("Escape")
	r.openMenu("More", "Look for repositories")
	r.Until("the repositories", inDialog+`?.querySelector('.found')`)
	r.Reach("Look again")
	r.Press("Enter")
	r.Until("the end of the search", `!`+inDialog+`.querySelector('[aria-busy]')`)
	r.Shot("projects-repositories")
	r.Press("Escape")

	r.Visit("projects/" + other)
	r.Until("the other project", `document.querySelector('.dh h2')?.innerText === 'Other'`)
	r.Reach("Archive")
	r.Press("Enter")
	r.yes("Archive")
	archived := func() (is, there bool) {
		for _, p := range list().GetProjects() {
			if p.GetId() == other {
				return p.GetArchived(), true
			}
		}
		return false, false
	}
	r.Eventually("the archived project", func() bool { is, _ := archived(); return is })
	r.Visit("projects/" + other + "?archived=yes")
	r.Until("it in the archive", `document.querySelector('.dh h2')?.innerText === 'Other'`)
	r.Reach("Delete for good")
	r.Press("Enter")
	r.yes("Delete")
	r.Eventually("no such project", func() bool { _, there := archived(); return !there })
}

func TestWorktreesOfAConversation(t *testing.T) {
	m := newModel(t)
	var dir, session string
	r := open(t, options{Path: "board", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		set(r, "tools.worktrees.fetch_base", "false")
		dir = repository(r, "harbor", map[string]string{"main.go": "package main\n"})
		if out, err := exec.Command("git", "-C", dir, "branch", "finished-work").CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		session = tasksTalk(r, "The parser", dir)
	}})
	client := worktreesv1connect.NewWorktreeServiceClient(r.Conn)
	owned := func() []*worktreesv1.OwnedTree {
		return ask(r, client.Owned, &worktreesv1.OwnedRequest{SessionId: session}).GetTrees()
	}
	r.Press("Escape")
	r.Visit("worktrees?tab=talks&session=" + session)
	r.See("It owns no worktree.")
	r.Until("that it may be changed", `(await import('/webapp/js/link/sessions.js')).writing(`+quoted(session)+`).can`)
	r.Reach("Make one and move it there")
	r.Press("Enter")
	r.Eventually("its worktree", func() bool { return len(owned()) == 1 && owned()[0].GetPresent() })
	r.Until("it on the page", `document.querySelector('.page:not([hidden]) .line')`)
	path := owned()[0].GetTree().GetPath()
	if err := os.WriteFile(filepath.Join(path, "main.go"), []byte("package main // changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.Reach("Settle all of them")
	r.Press("Enter")
	r.Until("the choices", inDialog+` && document.activeElement.getAttribute('role') === 'radio'`)
	r.Reach("Settle them")
	r.Press("Enter")
	r.Until("that work holds it", inDialog+`?.querySelector('.outcome.warn')?.innerText.includes('Choose what happens')`)
	if !owned()[0].GetPresent() {
		t.Fatal("The rule removed a worktree with changes in it.")
	}
	r.Shot("worktrees-finish")
	r.Reach("By the rule")
	r.Press("ArrowDown", "ArrowDown", "ArrowDown", "Space")
	r.Reach("Settle them")
	r.Press("Enter")
	r.Until("the warning", `document.activeElement.innerText === 'Cancel' && document.body.innerText.includes('Discard work?')`)
	r.ReachBack("Go on")
	r.Press("Enter")
	r.Eventually("no worktree", func() bool { return !owned()[0].GetPresent() })
	r.Until("the dialogs gone", `!`+inDialog)
	r.Reach("Make it again")
	r.Press("Enter")
	r.Eventually("the worktree again", func() bool { return owned()[0].GetPresent() })

	// One that no conversation owns takes one in, and a cleanup shows its plan first.
	ask(r, client.Create, &worktreesv1.CreateRequest{Directory: dir, Name: "spare"})
	r.Visit("worktrees/spare?folder=" + dir)
	r.Until("the spare one", `document.querySelector('.page:not([hidden]) .dh h2')?.innerText === 'spare'`)
	r.Reach("Move a conversation into it")
	r.Press("Enter")
	r.Until("the dialog", inDialog)
	r.choose("Conversation", "The parser")
	r.Reach("Move it")
	r.Press("Enter")
	r.Eventually("two worktrees", func() bool { return len(owned()) == 2 })
	r.Until("the dialog gone", `!`+inDialog)
	spare := filepath.Join(dir, ".worktrees", "spare")
	if err := os.WriteFile(filepath.Join(spare, "main.go"), []byte("package main // kept\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.ReachBack("Clean up")
	r.Press("Enter")
	r.Until("the dialog", inDialog)
	r.Reach("Show what would go")
	r.Press("Enter")
	r.Until("the plan", inDialog+`?.querySelector('.stackish')`)
	r.Until("the merged branch in it", inDialog+`.querySelector('.stackish').innerText.includes('finished-work')`)
	r.Shot("worktrees-cleanup")
	var plan string
	r.Eval(inDialog+`.querySelector('.stackish').innerText`, &plan)
	r.Reach("Clean up now")
	r.Press("Enter")
	r.Eventually("no merged branch", func() bool {
		for _, b := range ask(r, client.Audit, &worktreesv1.AuditRequest{Directory: dir}).GetBranches() {
			if b.GetName() == "finished-work" {
				return false
			}
		}
		return true
	})
	// It takes what the plan named and nothing else, and never one with work in it.
	for _, tree := range owned() {
		path := tree.GetTree().GetPath()
		if !tree.GetPresent() && (path == spare || !strings.Contains(plan, filepath.Base(path))) {
			t.Errorf("The cleanup took %s. Its plan was:\n%s", path, plan)
		}
	}
}

func TestGoalParts(t *testing.T) {
	m := newModel(t)
	m.URL = judged(t, m)
	var session string
	r := open(t, options{Path: "board", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = tasksTalk(r, "The parser", filepath.Dir(r.Dir))
		agent := agentv1connect.NewAgentServiceClient(r.Conn)
		m.On("tax number", say{Text: "I look at it.", Until: r.t.Context().Done()})
		ask(r, agent.SetGoal, &agentv1.SetGoalRequest{SessionId: session, Text: "The tax number is on it"})
		for _, command := range []string{"true", "test -d ."} {
			ask(r, agent.AddGate, &agentv1.AddGateRequest{SessionId: session, Command: command})
			ask(r, agent.AddSubgoal, &agentv1.AddSubgoalRequest{SessionId: session, Text: "Also " + command})
		}
	}})
	goal := func() *agentv1.Goal {
		for _, g := range ask(r, agentv1connect.NewAgentServiceClient(r.Conn).Goals, &agentv1.GoalsRequest{All: true}).GetGoals() {
			return g
		}
		return nil
	}
	r.Press("Escape")
	r.Visit("goals/" + session)
	r.Until("the goal", `document.querySelector('.page:not([hidden]) .addgate')`)
	r.Until("that it may be changed", `(await import('/webapp/js/link/sessions.js')).writing(`+quoted(session)+`).can`)
	r.Press("p")
	r.Eventually("the pause", func() bool { return goal().GetStatus() == "paused" })
	r.See("Why it is paused")
	r.Reach("Remove the gate true")
	r.Press("Enter")
	r.Eventually("one gate", func() bool { return len(goal().GetGates()) == 1 && goal().GetGates()[0].GetCommand() == "test -d ." })
	r.Reach("Remove every sub-goal")
	r.Press("Enter")
	r.yes("Remove them")
	r.Eventually("no sub-goal", func() bool { return len(goal().GetSubgoals()) == 0 })
	r.Until("Go on", `[...document.querySelectorAll('.page:not([hidden]) .btn')].some(b => b.innerText.startsWith('Go on'))`)
	r.ReachBack("Go on")
	r.Press("Enter")
	r.Eventually("the goal going on", func() bool { return goal().GetStatus() == "active" })
	r.ReachBack("Clear it")
	r.Press("Enter")
	r.yes("Clear it")
	r.Eventually("no goal", func() bool { return goal() == nil || goal().GetStatus() == "cleared" })
}

// TestCardWorker looks into a worker at work and stops it, both ways, and drives the helper model and the upkeep of the board.
func TestCardWorker(t *testing.T) {
	m := newModel(t)
	m.On("Draw the logo", say{Text: "I draw.", Until: t.Context().Done()})
	var id, rough, rougher string
	r := open(t, options{Path: "board", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		set(r, "kanban_dispatch.auto_decompose", "false")
		set(r, "kanban_dispatch.interval", "1s")
		rough = addCard(r, &kanbanv1.SaveRequest{Title: text("Something about fonts"), Triage: true}).GetId()
		rougher = addCard(r, &kanbanv1.SaveRequest{Title: text("Something about colors"), Triage: true}).GetId()
		id = addCard(r, &kanbanv1.SaveRequest{Title: text("Draw the logo"), Assignee: "default"}).GetId()
	}})
	r.Allow("404")
	open := func() *kanbanv1.Run {
		for _, run := range whole(r, id).GetRuns() {
			if run.GetEnded() == nil {
				return run
			}
		}
		return nil
	}
	r.Press("Escape")
	r.Visit("board/" + id + "?tab=attempts")
	r.Within(time.Minute, "the attempt", `document.querySelector('.attempt .st.run')`)
	r.Reach("More")
	for range 3 { // The first More may be the one of the board.
		if r.Has(".attempt .kv") {
			break
		}
		r.Eval(`document.querySelector('.attempt .btn').focus()`, nil)
		r.Press("Enter")
		r.Until("what the worker does", `document.querySelector('.attempt')?.innerText.includes('Its worker is alive')`)
	}
	r.Shot("card-inspect")
	first := open().GetId()
	r.Reach("Stop it")
	r.Press("Enter")
	set(r, "kanban_dispatch.enabled", "false")
	r.yes("Stop it")
	r.Eventually("the stopped attempt", func() bool { return open().GetId() != first })
	set(r, "kanban_dispatch.enabled", "true")
	var second int64
	r.Eventually("the next attempt", func() bool { second = open().GetId(); return second != 0 && second != first })
	r.Visit("board/" + id)
	r.Within(time.Minute, "the next worker", `document.querySelector('.carddrawer .ph .st.run')`)
	r.Reach("Stop its worker")
	r.Press("Enter")
	set(r, "kanban_dispatch.enabled", "false")
	r.yes("Stop the worker")
	r.Eventually("the reclaimed card", func() bool { return open().GetId() != second })

	r.Reach("Change the model")
	r.Press("Enter")
	r.Until("the dialog", inDialog)
	r.choose("Provider", "Local")
	r.choose("Model", "model-b")
	r.choose("Reasoning effort", "High")
	r.Reach("Use it")
	r.Press("Enter")
	r.Eventually("the model", func() bool {
		c := whole(r, id).GetTask()
		return c.GetModel() == "model-b" && c.GetEffort() == "high" && c.GetProvider() != ""
	})

	m.On("Draw the logo", say{Text: `{"est_tokens": 42000, "complexity": "M", "rationale": "It is one picture."}`})
	r.Visit("board/" + id + "?tab=worker")
	r.Reach("Estimate it")
	r.Press("Enter")
	r.Until("the estimate", `document.querySelector('.carddrawer .outcome')?.innerText.includes('Size M')`)
	r.Reach("Show it")
	r.Press("Enter")
	r.Until("what the worker is told", `[...document.querySelectorAll('.carddrawer pre')].some(e => e.innerText.includes('Draw the logo'))`)
	// It writes one rough card up, and gives nothing the other could be split by, which the card says.
	r.Visit("board/" + rough)
	r.Reach("Write it up")
	r.Press("Enter")
	r.Eventually("the card written up", func() bool {
		c := whole(r, rough).GetTask()
		return c.GetStatus() != "triage" && strings.Contains(c.GetBody(), "Understood.")
	})
	r.Visit("board/" + rougher)
	r.Reach("Split it")
	r.Press("Enter")
	r.Until("that it was not split", `document.querySelector('.carddrawer .stackish .outcome.bad')?.innerText.length > 5`)
	if status := whole(r, rougher).GetTask().GetStatus(); status != "triage" {
		t.Errorf("The card that was not split is in %s.", status)
	}

	r.Visit("board?view=upkeep")
	r.Reach("Clean it up")
	r.Press("Enter")
	r.yes("Clean it up")
	r.Until("what was cleaned", `document.querySelector('.page:not([hidden]) .deskmain > .scroll .outcome')?.innerText.length > 5`)
	r.Reach("Check it")
	r.Press("Enter")
	r.Until("both answers", `document.querySelectorAll('.page:not([hidden]) .deskmain > .scroll .outcome').length === 2`)
}
