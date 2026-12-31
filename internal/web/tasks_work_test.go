package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

// TestBoardWorker gives a card an assignee in the browser and follows the worker the server starts on it: it asks a question, the person answers
// it on the card, and the next worker finishes.
func TestBoardWorker(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	m.On("Draw the logo", say{Tool: "kanban_block", Args: map[string]any{"reason": "Red or blue?", "kind": "needs_input"}, Until: hold}, say{Text: "I asked."})
	r := open(t, options{Path: "board", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		set(r, "kanban_dispatch.interval", "1s")
	}})
	r.See("No task yet")
	r.Press("Escape", "n")
	r.Until("the title field", inDialog+` && document.activeElement.matches('input.in')`)
	r.Type("Draw the logo")
	r.Reach("Assignee")
	r.Type("def")
	r.Reach("Add the card")
	r.Press("Enter")
	r.Within(time.Minute, "the worker on the card", `document.querySelector('.carddrawer .st.run') && `+inColumn("Draw the logo", "running"))
	if workers := ask(r, kanban(r).Workers, &kanbanv1.WorkersRequest{}).GetWorkers(); len(workers) != 1 || workers[0].GetTitle() != "Draw the logo" {
		t.Fatalf("The server names no worker on the card: %v", workers)
	}
	r.Shot("board-running")
	close(hold)
	r.Within(time.Minute, "the question of the worker", `document.querySelector('.carddrawer .ask')?.innerText.includes('Red or blue?')`)
	m.On("Draw the logo", say{Tool: "kanban_complete", Args: map[string]any{"summary": "It is blue.", "result": "logo.svg"}}, say{Text: "Done."})
	r.Reach("Your answer")
	r.Type("Blue")
	time.Sleep(700 * time.Millisecond) // A question that just came takes no answer yet.
	r.Press("Enter")
	r.Within(time.Minute, "the finished card", inColumn("Draw the logo", "done"))
	r.Until("its result on the card", `document.querySelector('.carddrawer').innerText.includes('logo.svg')`)
	if c := cardOf(r, "Draw the logo"); c.GetStatus() != "done" || c.GetResult() != "logo.svg" {
		t.Errorf("The server has %v", c)
	}
	r.Reach("Card")
	r.Press("ArrowRight", "Space")
	r.Until("both attempts", `document.querySelectorAll('.attempt').length === 2`)
	r.Shot("board-attempts")
}

// repository makes a git repository with one commit in a folder of the test.
func repository(r *rig, name string, files map[string]string) string {
	r.t.Helper()
	dir := filepath.Join(filepath.Dir(r.Dir), name)
	for file, text := range files {
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			r.t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "one"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			r.t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// recipe is the file a project keeps its commands in.
func recipe(test string) string {
	text, _ := json.Marshal(map[string]any{"version": 1, "recipe": map[string]any{"name": "Shell project", "kind": "custom", "bootstrap": []string{}, "build": []string{"echo built"}, "test": []string{test}, "start": nil, "port": nil, "readinessPath": "/", "evidence": []string{}}})
	return string(text)
}

// TestProjects makes a project and changes it, and follows a check that takes longer than the two minutes a call may take to its end. A second one
// is stopped, and what it ran is gone.
func TestProjects(t *testing.T) {
	var dir string
	r := open(t, options{Path: "projects", Prepare: func(r *rig) {
		dir = repository(r, "harbor", map[string]string{"run.sh": "#!/bin/sh\ncat wait > /dev/null\nsleep \"$(cat wait)\"\necho all 12 tests passed\n", "wait": "130", ".icebath/environment.json": recipe("sh run.sh")})
	}})
	client := projectsv1connect.NewProjectServiceClient(r.Conn)
	project := func() *projectsv1.Project {
		for _, p := range ask(r, client.List, &projectsv1.ListRequest{Archived: true}).GetProjects() {
			return p
		}
		return nil
	}
	r.See("No project yet")
	r.Press("Escape", "n")
	r.Until("the name field", inDialog+` && document.activeElement.matches('input.in')`)
	r.Type("Harbor")
	r.Reach("Main folder")
	r.Type(dir)
	r.Shot("projects-new")
	r.Reach("Make it")
	r.Press("Enter")
	r.Eventually("the project", func() bool { return project().GetName() == "Harbor" && project().GetFolders()[0].GetPath() == dir })
	r.Until("the project on the page", `document.querySelector('.dh h2')?.innerText === 'Harbor'`)
	r.Until("the branch of its folder", `document.querySelector('.folder')?.innerText.includes('main')`)
	r.Shot("projects")
	r.Reach("Edit")
	r.Press("Enter")
	r.Until("the name", inDialog+` && document.activeElement.value === 'Harbor'`)
	r.Reach("What it is")
	r.Type("The invoice service")
	r.Reach("Save")
	r.Press("Enter")
	r.Eventually("the description", func() bool { return project().GetDescription() == "The invoice service" })

	// A check that takes 130 seconds.
	r.Until("the dialog gone", `!`+inDialog)
	r.Eval(`document.querySelector('.tabs [role=tab]').focus()`, nil)
	r.Press("ArrowRight", "Space")
	r.Until("the commands", `document.querySelector('.phases')?.innerText.includes('sh run.sh')`)
	r.Reach("Run it")
	began := time.Now()
	r.Press("Enter")
	r.Until("the running check", `document.querySelector('.checks .btn.no')?.innerText === 'Stop it'`)
	r.Shot("projects-checking")
	// It goes on while the person is somewhere else.
	r.Visit("goals")
	r.See("No conversation has a goal")
	r.Visit("projects/" + project().GetId() + "?part=check")
	r.Within(4*time.Minute, "the end of the check", `document.querySelector('.checks')?.innerText.includes('Everything passed.')`)
	if took := time.Since(began); took < 2*time.Minute {
		t.Errorf("The check was over after %s, so it says nothing about a long one.", took)
	}
	r.Until("its output", `document.querySelector('.checks').textContent.includes('all 12 tests passed')`)
	r.Shot("projects-checked")

	// The second one is stopped, and the server ends what it ran.
	if err := os.WriteFile(filepath.Join(dir, "wait"), []byte("977"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.Reach("Run it again")
	r.Press("Enter")
	sleeping := func() bool { return exec.Command("pgrep", "-f", "^sleep 977$").Run() == nil }
	r.Eventually("the command of the second check", sleeping)
	r.Reach("Stop it")
	r.Press("Enter")
	r.See("You stopped it.")
	r.Eventually("the command gone", func() bool { return !sleeping() })
	r.Shot("projects-stopped")

	// A failure is a failure.
	if err := os.WriteFile(filepath.Join(dir, "run.sh"), []byte("echo one test broke\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.Reach("Run it again")
	r.Press("Enter")
	r.Within(time.Minute, "the failure", `document.querySelector('.checks .outcome.bad')?.innerText.includes('exit code 3')`)
	r.Until("its output open", `document.querySelector('.checks details[open] pre')?.innerText.includes('one test broke')`)
	r.Shot("projects-failed")

	// The commands are changed here, and the next look finds them.
	r.ReachBack("Edit the commands")
	r.Press("Enter")
	r.Until("the commands in the form", inDialog+`?.querySelectorAll('textarea')[2].value === 'sh run.sh'`)
	r.Reach("Test")
	r.Clear()
	r.Type("true")
	r.Reach("Save them")
	r.Press("Enter")
	r.Until("the new command", `!`+inDialog+` && [...document.querySelectorAll('.phaseline code')].some(e => e.innerText === 'true')`)
	if text, _ := os.ReadFile(filepath.Join(dir, ".icebath/environment.json")); !strings.Contains(string(text), `"true"`) {
		t.Errorf("The file has %s", text)
	}
}

// TestWorktrees makes a worktree and settles it, first by the server's own rule, which keeps work, then by discarding it.
func TestWorktrees(t *testing.T) {
	var dir string
	r := open(t, options{Path: "worktrees", Prepare: func(r *rig) {
		dir = repository(r, "harbor", map[string]string{"main.go": "package main\n"})
		set(r, "tools.worktrees.fetch_base", "false")
	}})
	r.Allow("412", "400")
	client := worktreesv1connect.NewWorktreeServiceClient(r.Conn)
	names := func() (out []string) {
		for _, tree := range ask(r, client.Audit, &worktreesv1.AuditRequest{Directory: dir}).GetTrees() {
			out = append(out, tree.GetName())
		}
		return out
	}
	r.See("Which repository?")
	r.Press("Escape")
	r.Reach("Repository")
	r.Type(dir)
	r.Press("Enter")
	r.See("No worktree here")
	// Arriving where there is nothing puts the keyboard on what fills it, so its key is not typed into the field.
	r.Until("the focus on the action that fills the page", `document.activeElement.matches('.empty .btn') && document.activeElement.innerText === 'New worktree'`)
	r.Press("n")
	r.Until("the name field", inDialog+` && document.activeElement.matches('input.in')`)
	r.Type("fix-footer")
	r.Press("Enter")
	r.Eventually("the worktree", func() bool { return len(names()) == 1 && strings.Contains(names()[0], "fix-footer") })
	r.Until("it on the page", `document.querySelector('.dh h2')?.innerText.includes('fix-footer')`)
	r.Until("its state", `document.querySelector('.split .d')?.innerText.match(/would be lost|not pushed|uncommitted/)`)
	r.Shot("worktrees")

	// Work in it is kept by the rule of the server, which says why.
	path := filepath.Join(dir, ".worktrees", names()[0])
	if err := os.WriteFile(filepath.Join(path, "main.go"), []byte("package main // changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.Reach("Settle it")
	r.Press("Enter")
	r.Until("the choices", inDialog+`?.innerText.includes('It has uncommitted changes')`)
	r.Shot("worktrees-settle")
	r.Reach("Settle it")
	r.Press("Enter")
	r.Until("why it stays", `!`+inDialog+` && document.querySelector('.toast.warn')?.innerText.includes('uncommitted')`)
	if len(names()) != 1 {
		t.Fatal("The rule of the server removed a worktree with changes in it.")
	}
	r.Shot("worktrees-kept")

	// Archived, it is gone and can be brought back.
	r.Press("s")
	r.Until("the choices", inDialog+`?.querySelector('.how')`)
	r.Until("the focus on them", `document.activeElement.getAttribute('role') === 'radio'`)
	r.Press("ArrowDown", "ArrowDown", "Space")
	r.Reach("Settle it")
	r.Press("Enter")
	r.Eventually("no worktree", func() bool { return len(names()) == 0 })
	r.Until("the dialog gone", `!`+inDialog)
	if archives := ask(r, client.Audit, &worktreesv1.AuditRequest{Directory: dir}).GetArchives(); len(archives) != 1 {
		t.Fatalf("There are %d archives.", len(archives))
	}
	r.Visit("worktrees?tab=archives&folder=" + dir)
	r.Until("the archive", `document.querySelector('.grid tbody tr[data-row]')?.innerText.includes('fix-footer')`)
	r.Shot("worktrees-archives")
	r.Reach("Bring it back")
	r.Press("Enter")
	r.Until("the dialog", inDialog)
	r.Reach("Bring it back")
	r.Press("Enter")
	r.Eventually("the worktree again", func() bool { return len(names()) == 1 })
	if text, _ := os.ReadFile(filepath.Join(path, "main.go")); !strings.Contains(string(text), "changed") {
		t.Errorf("The change is not back: %s", text)
	}
}

// TestWorktreesByPassword shows a browser that signed in with the password what the server says to it, and the way on.
func TestWorktreesByPassword(t *testing.T) {
	r := open(t, options{Door: true, Path: "worktrees", Prepare: func(r *rig) {
		dir := repository(r, "harbor", map[string]string{".icebath/environment.json": recipe("true")})
		ask(r, projectsv1connect.NewProjectServiceClient(r.Conn).Create, &projectsv1.CreateRequest{Name: "Harbor", Folders: []string{dir}})
	}})
	r.Allow("401", "403")
	r.Until("the door", `document.activeElement?.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.See("Git worktrees on the server's computer can only be used by a client on that computer.")
	r.See("Open this page from the terminal")
	r.Until("no broken page and nothing to press that is refused", `!document.querySelector('.page:not([hidden]) .broken') && !document.body.innerText.includes('New worktree')`)
	r.Shot("worktrees-password")
	r.Visit("projects?part=check")
	r.See("Project verification on the server's computer can only be run from a client on that computer.")
	r.See("Open this page from the terminal")
	r.Shot("projects-password")
}

// judged is a model that also answers the judge of a goal, which asks without a stream.
func judged(t *testing.T, m *model) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		body := new(strings.Builder)
		if request.Method == http.MethodPost {
			var ask map[string]any
			_ = json.NewDecoder(request.Body).Decode(&ask)
			text, _ := json.Marshal(ask)
			body.Write(text)
			if strings.Contains(body.String(), "BLOCKED, not DONE") {
				answer, _ := json.Marshal(`{"verdict": "done", "reason": "The footer is there."}`)
				if ask["stream"] == true {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, "data: {\"id\":\"x\",\"object\":\"chat.completion.chunk\",\"model\":\"model-a\",\"choices\":[{\"index\":0,\"delta\":{\"content\":%s},\"finish_reason\":null}]}\n\n", answer)
					fmt.Fprint(w, "data: {\"id\":\"x\",\"object\":\"chat.completion.chunk\",\"model\":\"model-a\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
					return
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"id":"x","object":"chat.completion","model":"model-a","choices":[{"index":0,"message":{"role":"assistant","content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`, answer)
				return
			}
		}
		again := request.Clone(request.Context())
		again.Body = http.NoBody
		if body.Len() > 0 {
			again.Body = readCloser{strings.NewReader(body.String())}
		}
		m.answer(w, again)
	}))
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	return server.URL + "/v1"
}

type readCloser struct{ *strings.Reader }

func (readCloser) Close() error { return nil }

// TestGoals gives a conversation a goal with a gate, and follows it until the gate passes and the judge says it is done.
func TestGoals(t *testing.T) {
	m := newModel(t)
	m.URL = judged(t, m)
	hold := make(chan struct{})
	m.On("footer", say{Text: "The footer is there.", Until: hold})
	var session, folder string
	r := open(t, options{Path: "board", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		quietBoard(r)
		folder = filepath.Join(filepath.Dir(r.Dir), "harbor")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		created := ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Create, &sessionsv1.CreateRequest{Directory: folder, Title: "The invoice footer"})
		session = created.GetSession().GetId()
		ask(r, agentv1connect.NewAgentServiceClient(r.Conn).Send, &agentv1.SendRequest{SessionId: session, Text: "Hello"})
	}})
	client := agentv1connect.NewAgentServiceClient(r.Conn)
	goal := func() *agentv1.Goal {
		for _, g := range ask(r, client.Goals, &agentv1.GoalsRequest{All: true}).GetGoals() {
			if g.GetSessionId() == session {
				return g
			}
		}
		return nil
	}
	r.Press("Escape")
	r.Visit("goals")
	r.See("No conversation has a goal")
	r.Press("n")
	r.Until("the dialog", inDialog)
	r.Until("the conversation to choose", inDialog+`.querySelector('select').innerText.includes('The invoice footer')`)
	r.Reach("Conversation")
	r.Type("The inv")
	r.Reach("What should be reached")
	r.Type("The footer is on every invoice")
	r.Shot("goals-new")
	r.Reach("Set it and start")
	r.Press("Enter")
	r.Eventually("the goal", func() bool { return goal().GetText() == "The footer is on every invoice" })
	r.Until("the goal on the page", `document.querySelector('.dh h2')?.innerText === 'The footer is on every invoice'`)
	r.Reach("A command that has to pass")
	r.Type("test -d .")
	r.Press("Enter")
	r.Eventually("the gate", func() bool { return len(goal().GetGates()) == 1 && goal().GetGates()[0].GetCommand() == "test -d ." })
	r.Until("a gate that did not run", `document.querySelector('.page:not([hidden]) .line')?.innerText.includes('did not run yet')`)
	r.Reach("Something that has to be true as well")
	r.Type("It has the tax number")
	r.Press("Enter")
	r.Eventually("the sub-goal", func() bool { return len(goal().GetSubgoals()) == 1 })
	r.Shot("goals")
	close(hold)
	r.Eventually("the passed gate", func() bool { g := goal().GetGates()[0]; return g.ExitCode != nil && g.GetExitCode() == 0 })
	r.Eventually("the goal done", func() bool { return goal().GetStatus() == "done" })
	r.Visit("goals/" + session + "?all=yes")
	r.Until("the gate that passed", `document.querySelector('.page:not([hidden]) .line')?.innerText.includes('passes')`)
	r.Shot("goals-done")
	r.Reach("Open the conversation")
	r.Press("Enter")
	r.Until("its conversation", `location.pathname === '/webapp/chat/`+session+`'`)
	r.See("The invoice footer")
}
