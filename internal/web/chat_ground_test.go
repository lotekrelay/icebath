package web

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1/checkpointsv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"

	"google.golang.org/protobuf/types/known/timestamppb"
)

// groundSide is the open panel of the conversation.
const groundSide = `document.querySelector('.page:not([hidden]) section.panel')`

// groundFree lets the agent work without asking, since these tests are about what it leaves behind.
func groundFree(r *rig) {
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "tools.edit_approval", Value: "off"})
	ask(r, approvalsv1connect.NewApprovalsServiceClient(r.Conn).Mode, &approvalsv1.ModeRequest{Mode: "off"})
}

// groundFile puts a file into the folder conversations work in.
func groundFile(r *rig, name, text string) string {
	r.t.Helper()
	path := filepath.Join(filepath.Dir(r.Dir), "home", name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
	return path
}

func groundText(path string) string {
	text, _ := os.ReadFile(path)
	return string(text)
}

// groundOpen opens a panel by its name in the palette.
func groundOpen(r *rig, name string) {
	r.t.Helper()
	r.Press("Ctrl+K")
	r.Until("the palette", `document.activeElement?.matches('dialog input, [role=dialog] input')`)
	r.Type(name)
	r.Until("the command", `[...document.querySelectorAll('[role=dialog] [role=option], dialog [role=option]')].some(o => o.innerText.trim().startsWith(`+quoted(name)+`))`)
	r.Press("Enter")
	r.Until("the panel "+name, groundSide+`?.innerText.includes(`+quoted(name)+`)`)
}

// groundSaid is what the person said in the conversation, as the server has it.
func groundSaid(r *rig, session string) []string {
	var all []string
	for _, m := range r.Stored(session) {
		if m.GetRole() == sessionsv1.Role_ROLE_USER {
			all = append(all, m.GetText())
		}
	}
	return all
}

// TestChatGroundCheckpoints turns checkpoints on, looks at what the agent changed, restores one file and undoes that, all from the browser.
func TestChatGroundCheckpoints(t *testing.T) {
	m := newModel(t)
	var main, extra string
	r := talk(t, m, options{Prepare: func(r *rig) {
		groundFree(r)
		ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "tools.checkpoints.enabled", Value: "false", Consented: true})
		if err := os.MkdirAll(filepath.Join(filepath.Dir(r.Dir), "home", "project"), 0o700); err != nil {
			t.Fatal(err)
		}
		main, extra = groundFile(r, "project/main.go", "package main\n\nfunc main() { println(\"one\") }\n"), filepath.Join(filepath.Dir(r.Dir), "home", "project", "extra.go")
		m.On("Change the greeting", say{Tool: "patch", Args: map[string]any{"mode": "replace", "path": main, "old_string": `println("one")`, "new_string": `println("two")`}},
			say{Tool: "write_file", Args: map[string]any{"path": extra, "content": "package main\n\nvar extra = 1\n"}}, say{Text: "Both files are written."})
	}})
	// The conversation works in a project, as the home folder gets no checkpoints.
	r.Visit("chat/" + ask(r, r.sessions().Create, &sessionsv1.CreateRequest{Directory: filepath.Dir(main), Source: "webapp"}).GetSession().GetId())
	r.Say("Hello")
	session := r.Session()
	r.See("Understood.")
	saved := checkpointsv1connect.NewCheckpointServiceClient(r.Conn)
	if ask(r, saved.List, &checkpointsv1.ListRequest{SessionId: session}).GetEnabled() {
		t.Fatal("Checkpoints were on already, so the test proves nothing about turning them on.")
	}
	r.Idle(session)
	r.Type("/rollback")
	r.Press("Enter")
	r.See("Checkpoints are off")
	r.Shot("checkpoints-off")
	r.Reach("Turn them on")
	r.Press("Enter")
	r.Eventually("checkpoints turned on", func() bool { return ask(r, saved.List, &checkpointsv1.ListRequest{SessionId: session}).GetEnabled() })
	r.See("No checkpoints yet")
	r.Press("Escape")
	r.Say("Change the greeting")
	r.Within(2*time.Minute, "the reply", `document.body.innerText.includes('Both files are written.')`)
	r.Idle(session)
	if all := groundSaid(r, session); !slices.Equal(all, []string{"Hello", "Change the greeting"}) || strings.Contains(r.text(), "Read while it worked") {
		t.Errorf("The person said %q, and the page shows it as a word into a reply.", all)
	}
	r.Press("Alt+H")
	r.Reach("Your messages")
	r.Press("ArrowRight", "Enter")
	r.Until("the checkpoints", groundSide+`.querySelectorAll('.point').length >= 1`)
	r.Shot("checkpoints")
	r.Eval(groundSide+`.querySelector('.point:last-child').focus()`, nil)
	r.Press("Enter")
	r.See("What changed since then:")
	r.Reach("main.go")
	r.Press("Enter")
	r.Until("the difference", groundSide+`.querySelector('.diff .a')?.innerText.includes('two') && `+groundSide+`.querySelector('.diff .d')?.innerText.includes('one')`)
	r.Gone("Nothing changed")
	r.Shot("checkpoint")
	r.Reach("Restore this file")
	r.Press("Enter")
	r.See("goes back to how it was then.")
	r.Shot("restore-question")
	r.Reach("Restore")
	r.Press("Enter")
	r.See("Restored main.go")
	if !strings.Contains(groundText(main), `"one"`) || groundText(extra) == "" {
		t.Fatalf("Restoring main.go left %q, and extra.go is %q.", groundText(main), groundText(extra))
	}
	r.Shot("restored")
	r.Reach("Undo the restore")
	r.Press("Enter")
	r.See("The files go back to how they were right before it.")
	r.Reach("Restore")
	r.Press("Enter")
	r.Eventually("the change of the agent again", func() bool { return strings.Contains(groundText(main), `"two"`) })
	// The room they take, and clearing them out for good.
	r.Visit("chat/" + session + "?panel=history&about=storage")
	r.Until("the project in the store", groundSide+`?.innerText.includes('/home/project')`)
	r.Shot("storage")
	r.Reach("Delete all")
	r.Press("Enter")
	r.See("this cannot be undone")
	r.Reach("Delete all")
	r.Press("Enter")
	r.Eventually("an empty store", func() bool {
		return len(ask(r, saved.List, &checkpointsv1.ListRequest{SessionId: session}).GetCheckpoints()) == 0
	})
}

// TestChatGroundGoBack goes back to an earlier message, changes it and sends it, and branches before another one.
func TestChatGroundGoBack(t *testing.T) {
	r := talk(t, newModel(t), options{})
	for i, text := range []string{"alpha question", "beta question", "gamma question"} {
		r.Say(text)
		r.Until("the reply", `document.body.innerText.split('Understood.').length > `+string(rune('1'+i)))
		r.Idle(r.Session())
	}
	first := r.Session()
	r.Press("Alt+H")
	r.Until("the messages", groundSide+`.querySelectorAll('.said-line').length === 3`)
	r.Shot("history")
	r.Eval(groundSide+`.querySelectorAll('.said-line')[1].querySelector('button').focus()`, nil)
	r.Reach("Go back to it")
	r.Press("Enter")
	r.See("1 later message of yours included")
	r.Shot("go-back")
	r.Reach("Go back")
	r.Press("Enter")
	r.Until("the text in the field", message+`.value === 'beta question' && document.activeElement === `+message)
	if all := groundSaid(r, first); len(all) != 3 {
		t.Fatalf("The conversation changed before anything was sent: %q", all)
	}
	r.Press("End")
	r.Type(" changed")
	r.Press("Enter")
	r.Eventually("the conversation to go on from there", func() bool {
		return slices.Equal(groundSaid(r, first), []string{"alpha question", "beta question changed"})
	})
	r.Idle(first)
	r.Press("Alt+H")
	r.Until("the messages", groundSide+`.querySelectorAll('.said-line').length === 2`)
	r.Eval(groundSide+`.querySelectorAll('.said-line')[0].querySelector('button').focus()`, nil)
	r.Reach("Branch before it")
	r.Press("Enter")
	r.Until("the branch", `!location.pathname.endsWith(`+quoted(first)+`)`)
	r.Until("its text in the field", message+`.value === 'beta question changed'`)
	if all := groundSaid(r, r.Session()); !slices.Equal(all, []string{"alpha question"}) {
		t.Fatalf("The branch holds %q.", all)
	}
	if all := groundSaid(r, first); len(all) != 2 {
		t.Fatalf("The branch changed the first conversation: %q", all)
	}
}

// TestChatGroundFolder reads, changes and renames a file of the folder, and is told when somebody else changed it meanwhile.
func TestChatGroundFolder(t *testing.T) {
	var notes string
	r := talk(t, newModel(t), options{Prepare: func(r *rig) { notes = groundFile(r, "notes.md", "# Notes\n\nFirst line.\n") }})
	r.Say("Hello")
	session := r.Session()
	r.Idle(session)
	groundOpen(r, "Folder")
	r.See("notes.md")
	r.Shot("folder")
	r.Eval(`[...`+groundSide+`.querySelectorAll('.fsline')].find(e => e.innerText.trim() === 'notes.md').focus()`, nil)
	r.Press("Enter")
	r.See("First line.")
	r.Shot("file")
	r.Reach("Change it")
	r.Press("Enter")
	r.Reach("Text of notes.md")
	r.Press("Ctrl+End")
	r.Type("Mine.")
	if err := os.WriteFile(notes, []byte("# Notes\n\nTheirs.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Reach("Save")
	r.Press("Enter")
	r.See("The file changed since you opened it")
	if groundText(notes) != "# Notes\n\nTheirs.\n" {
		t.Fatal("The file was written before the person said so.")
	}
	r.Reach("Save mine")
	r.Press("Enter")
	r.Eventually("the text of the person", func() bool { return groundText(notes) == "# Notes\n\nFirst line.\nMine." })
	r.See("Mine.")
	r.Reach("Rename")
	r.Press("Enter")
	r.Reach("New name")
	r.Press("Ctrl+A")
	r.Type("diary.md")
	r.Press("Enter")
	r.Eventually("the new name", func() bool {
		return strings.HasSuffix(groundText(filepath.Join(filepath.Dir(notes), "diary.md")), "Mine.")
	})
	r.Reach("Put it into the message")
	r.Press("Enter")
	r.Until("the reference in the message", message+`.value.includes('@file:') && `+message+`.value.includes('diary.md')`)
}

// TestChatGroundProcesses follows a background process, types into it and stops it.
func TestChatGroundProcesses(t *testing.T) {
	m := newModel(t)
	m.On("Start the echo", say{Tool: "terminal", Args: map[string]any{"command": `echo ready $((40+2)); while read -r line; do echo "heard $line"; done; sleep 300`, "background": true, "pty": true}}, say{Text: "It runs."})
	r := talk(t, m, options{Prepare: func(r *rig) {
		groundFree(r)
		groundFile(r, ".zshrc", "") // Without one, zsh asks a new user how to set it up before it runs anything on a terminal.
	}})
	r.Say("Start the echo")
	session := r.Session()
	r.See("It runs.")
	r.Idle(session)
	r.Type("/processes")
	r.Press("Enter")
	r.Until("the process", groundSide+`?.querySelector('.proc-line')`)
	r.Reach("echo ready")
	r.Press("Enter")
	r.See("ready 42")
	r.Reach("Type into it")
	r.Type("hello there")
	r.Press("Enter")
	r.See("heard hello there")
	r.Shot("process")
	processes := terminalv1connect.NewProcessServiceClient(r.Conn)
	r.Reach("Stop it")
	r.Press("Enter")
	r.Eventually("no running process", func() bool {
		for _, p := range ask(r, processes.List, &terminalv1.ListRequest{SessionId: session}).GetProcesses() {
			if p.GetStatus() == "running" {
				return false
			}
		}
		return true
	})
}

// TestChatGroundContext opens what fills the context and what was used, with the numbers of the server.
func TestChatGroundContext(t *testing.T) {
	r := talk(t, newModel(t), options{})
	r.Say("Hello")
	session := r.Session()
	r.See("Understood.")
	r.Idle(session)
	r.Shot("column")
	r.Type("/context")
	r.Press("Enter")
	r.Until("the breakdown", groundSide+`?.querySelectorAll('.breakdown > div').length > 1`)
	view := ask(r, r.agent().ContextView, &agentv1.ContextViewRequest{SessionId: session})
	for _, c := range view.GetCategories() {
		if c.GetTokens() > 0 {
			r.See(c.GetLabel())
		}
	}
	r.Shot("context")
	r.Press("Escape")
	r.Type("/usage")
	r.Press("Enter")
	r.Until("the usage", groundSide+`?.innerText.includes('Usage') && `+groundSide+`.innerText.length > 80`)
	r.Shot("usage")
	r.Press("Escape")
	r.Type("/size")
	r.Press("Enter")
	r.Until("the size of the prompt", groundSide+`?.querySelectorAll('.breakdown > div').length > 1`)
	r.Shot("prompt-size")
}

// TestChatGroundBranchOfAnImport branches from a message of an imported conversation, for which the server takes no request ID.
func TestChatGroundBranchOfAnImport(t *testing.T) {
	var id string
	r := talk(t, newModel(t), options{Prepare: func(r *rig) {
		say := func(role sessionsv1.Role, text string, at int) *sessionsv1.Message {
			return &sessionsv1.Message{Role: role, Text: text, Time: timestamppb.New(time.Date(2026, 5, 1, 10, at, 0, 0, time.UTC))}
		}
		done := ask(r, r.sessions().Import, &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{Session: &sessionsv1.Session{Title: "Long ago", Directory: "/srv/old", Source: "webapp"},
			Messages: []*sessionsv1.Message{say(sessionsv1.Role_ROLE_USER, "alpha question", 1), say(sessionsv1.Role_ROLE_ASSISTANT, "alpha answer", 2), say(sessionsv1.Role_ROLE_USER, "beta question", 3), say(sessionsv1.Role_ROLE_ASSISTANT, "beta answer", 4)}}}})
		id = done.GetIds()[0]
	}})
	r.Allow("400")
	r.Visit("chat/" + id + "?panel=history")
	r.Until("the messages", groundSide+`?.querySelectorAll('.said-line').length === 2`)
	r.Reach("Branch before it")
	r.Press("Enter")
	r.Until("the branch", `/^\/webapp\/chat\/.+/.test(location.pathname) && !location.pathname.endsWith(`+quoted(id)+`)`)
	r.Until("its text in the field", message+`.value === 'beta question'`)
	if all := groundSaid(r, r.Session()); !slices.Equal(all, []string{"alpha question"}) {
		t.Fatalf("The branch holds %q.", all)
	}
}
