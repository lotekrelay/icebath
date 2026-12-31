package running_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/system/running"
)

func TestMain(m *testing.M) { harness.Main(m) }

// nav is the window's, for the tests that go to the page as a command of the server does.
var nav shell.Nav

var steer = component.View(func(c *state.Ctx) element.Node {
	nav = state.Use(c, shell.Current)
	return nil
})

func start(t *testing.T, o harness.Options) *harness.Rig {
	prepare := o.Prepare
	o.Prepare = func(dir string, conn link.Conn) {
		// A zsh without a startup file asks its first questions before it runs anything.
		if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".zshrc"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if prepare != nil {
			prepare(dir, conn)
		}
	}
	o.Places = []shell.Place{{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{
		{ID: "services", Title: "Services", Targets: []string{"processes", "ps", "jobs"}, View: func(v shell.Visit) element.Node {
			return element.Fragment(steer(), running.View(v))
		}, Count: running.Count}}}}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// command is a background command the scripted model runs.
type command struct {
	text string
	pty  bool
}

// chat starts a chat that has the agent start commands in the background, and waits until the server lists them.
func chat(t *testing.T, conn link.Conn, model *harness.Model, name string, commands ...command) string {
	t.Helper()
	ctx := background(t)
	var turns []harness.Say
	for _, c := range commands {
		turns = append(turns, harness.Say{Tool: "terminal", Args: map[string]any{"command": c.text, "background": true, "pty": c.pty}})
	}
	model.On("RUN "+name, append(turns, harness.Say{Text: "They run."})...)
	made, err := sessionsv1connect.NewSessionServiceClient(conn).Create(ctx, &sessionsv1.CreateRequest{Title: name, Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	id := made.GetSession().GetId()
	if _, err := agentv1connect.NewAgentServiceClient(conn).Send(ctx, &agentv1.SendRequest{SessionId: id, Text: "RUN " + name, RequestId: name}); err != nil {
		t.Fatal(err)
	}
	// A busy computer takes its time to start an agent. What it is at says whether it works or hangs.
	for end := time.Now().Add(90 * time.Second); len(listed(t, conn, id)) < len(commands); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			live, err := agentv1connect.NewAgentServiceClient(conn).Live(background(t), &agentv1.LiveRequest{})
			t.Fatalf("The agent started %d of %d commands.\nThe model was asked: %q\nThe tools said: %q\nThe server runs: %v %v", len(listed(t, conn, id)), len(commands),
				model.Asked(), model.Told(), live.GetSessions(), err)
		}
	}
	return id
}

// listed returns the processes of a chat, or of the profile when session is empty.
func listed(t *testing.T, conn link.Conn, session string) []*terminalv1.Process {
	t.Helper()
	got, err := terminalv1connect.NewProcessServiceClient(conn).List(background(t), &terminalv1.ListRequest{SessionId: session})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetProcesses()
}

func alive(t *testing.T, conn link.Conn) int {
	n := 0
	for _, p := range listed(t, conn, "") {
		if p.GetStatus() == "running" {
			n++
		}
	}
	return n
}

const counting = "i=0; while true; do i=$((i+1)); echo count $i; sleep 0.2; done"

// echo is an interactive program that says when it is ready.
var echo = command{text: "echo ready; cat", pty: true}

func process(t *testing.T, conn link.Conn, text string) *terminalv1.Process {
	t.Helper()
	for _, p := range listed(t, conn, "") {
		if p.GetCommand() == text {
			return p
		}
	}
	t.Fatalf("The server lists no process %q.", text)
	return nil
}

// TestProcessIsFollowedTypedIntoAndStopped works by keyboard alone at every size, and reads each step back from the server.
func TestProcessIsFollowedTypedIntoAndStopped(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			model := harness.NewModel(t)
			o.Prepare = func(_ string, conn link.Conn) {
				model.Connect(t, conn)
				chat(t, conn, model, "Dev servers", echo, command{text: counting}, command{text: "echo boom; exit 3"})
				chat(t, conn, model, "Nightly job", command{text: "sleep 300"})
			}
			r := start(t, o)
			r.See("Dev servers")
			r.See("Nightly job")
			r.See("exit code 3")
			r.See("3 processes run, 1 ended")
			r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Processes" })
			r.Shot("processes-" + name)

			r.Keys("i")
			r.Until("the input to have the keyboard", func() bool { return r.Focused().Role() == "textbox" })
			r.Until("what it wrote", func() bool {
				return strings.Contains(process(t, r.Conn, echo.text).GetOutputTail(), "ready") && !r.Shows("No output so far")
			})
			r.Type("good morning")
			r.Keys("enter")
			r.Until("the process to have the line", func() bool {
				return strings.Count(process(t, r.Conn, echo.text).GetOutputTail(), "good morning") == 2
			})
			r.Until("the line in the output", func() bool { return strings.Count(r.Text(), "good morning") == 2 })
			r.See("Type a line") // The input is empty again.
			r.Shot("typed-" + name)

			// Text without Enter, and then the end of the input, as Ctrl+D does in a terminal.
			r.Type("half")
			r.See("Send without Enter")
			r.Keys("ctrl+d")
			r.See("Type a line")
			r.Keys("enter")
			r.Until("the line that was sent in two parts", func() bool { return strings.Count(process(t, r.Conn, echo.text).GetOutputTail(), "half") == 2 })
			r.Keys("ctrl+d")
			r.Until("the program to end", func() bool { return process(t, r.Conn, echo.text).GetStatus() == "exited" })
			r.Until("the page to say it ended", func() bool { return !r.Shows("Type a line") })

			// The other one is stopped, after a question that starts on Cancel.
			if name == "small" {
				r.Until("the output to have the keyboard", func() bool { return r.Focus() == "log Output" })
				r.Keys("esc")
			}
			r.Until("the list to have the keyboard, not "+r.Focus(), func() bool { return r.Focus() == "listbox Processes" })
			r.Keys("home", "down")
			r.Shot("ended-" + name)
			r.Keys("x")
			r.See("Stop this process?")
			r.Shot("stop-question-" + name)
			r.Keys("enter")
			r.Gone("Stop this process?")
			if got := process(t, r.Conn, counting).GetStatus(); got != "running" {
				t.Fatalf("The process is %s although the person said no.", got)
			}
			r.Keys("x")
			r.See("Stop this process?")
			r.Keys("y")
			r.Until("the process to stop", func() bool { return process(t, r.Conn, counting).GetCompletionReason() == "killed" })
			r.See("stopped")
			if r.Shows("-15") {
				t.Errorf("A stopped process reads by its exit status:\n%s", r.Text())
			}
			r.Shot("stopped-" + name)
		})
	}
}

// TestRefusedInputKeepsTheText sends a line that is longer than the server takes.
func TestRefusedInputKeepsTheText(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		chat(t, conn, model, "Dev servers", echo)
	}})
	r.See("echo ready; cat")
	r.Keys("i")
	r.Until("the input to have the keyboard", func() bool { return r.Focused().Role() == "textbox" })
	long := strings.Repeat("x", 70000)
	r.Paste(long)
	r.See("Send without Enter")
	r.Keys("ctrl+d")
	r.See("The input was not sent")
	r.Shot("input-refused")
	if got := r.Focused().Text(); !strings.Contains(got, "xxxxxxxx") {
		t.Errorf("The refused text is gone from the input, which holds %.40q.", got)
	}
}

func TestStopAllAcrossChats(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			model := harness.NewModel(t)
			first := ""
			o.Prepare = func(_ string, conn link.Conn) {
				model.Connect(t, conn)
				first = chat(t, conn, model, "Dev servers", command{text: "sleep 301"}, command{text: "sleep 302"})
				chat(t, conn, model, "Nightly job", command{text: "sleep 303"}, command{text: "sleep 304"})
			}
			r := start(t, o)
			r.See("4 processes run")

			// One chat's processes stop together, and the other chat keeps its own.
			r.See("sleep 301")
			r.Keys("home", "shift+x")
			r.See("Stop the 2 processes of this chat?")
			r.Keys("y")
			r.Until("the chat's processes to stop", func() bool { return alive(t, r.Conn) == 2 })
			for _, p := range listed(t, r.Conn, first) {
				if p.GetStatus() == "running" {
					t.Errorf("%s still runs.", p.GetCommand())
				}
			}
			r.See("Stopped 2 processes.")
			r.See("2 processes run, 2 ended")

			r.Keys("a")
			r.See("Stop all 2 processes?")
			r.See("sleep 304")
			r.Shot("stop-all-" + name)
			r.Keys("enter")
			r.Gone("Stop all 2 processes?")
			if n := alive(t, r.Conn); n != 2 {
				t.Fatalf("%d processes run although the person said no.", n)
			}
			r.Keys("a")
			r.See("Stop all 2 processes?")
			r.Keys("y")
			r.Until("every process to stop", func() bool { return alive(t, r.Conn) == 0 })
			r.See("0 processes run, 4 ended")
			if r.Shows("Stop all") {
				t.Errorf("Nothing runs, and the page still offers to stop it all:\n%s", r.Text())
			}
		})
	}
}

// TestStopAllReachesEveryChat stops the processes of two chats with one answer.
func TestStopAllReachesEveryChat(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		chat(t, conn, model, "Dev servers", command{text: "sleep 301"}, command{text: "sleep 302"})
		chat(t, conn, model, "Nightly job", command{text: "sleep 303"})
	}})
	r.See("3 processes run")
	r.TabTo("button", "Stop all")
	r.Keys("enter")
	r.See("Stop all 3 processes?")
	r.Keys("y")
	r.Until("every process to stop", func() bool { return alive(t, r.Conn) == 0 })
	r.See("Stopped 3 processes.")
}

// TestHiddenOutputShowsAgain has the agent close the view of a process that keeps running. A chat gets the tool for it when it starts while
// a client shows a process, so the page shows another chat's first.
func TestHiddenOutputShowsAgain(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		chat(t, conn, model, "Nightly job", command{text: "echo first; sleep 300"})
	}})
	r.See("first")
	session := chat(t, r.Conn, model, "Dev servers", command{text: counting})
	r.See("Dev servers")
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Processes" })
	r.Keys("end")
	r.See("count 1")
	model.On("CLOSE", harness.Say{Tool: "close_terminal", Args: map[string]any{"process_id": process(t, r.Conn, counting).GetId()}}, harness.Say{Text: "Closed."})
	if _, err := agentv1connect.NewAgentServiceClient(r.Conn).Send(background(t), &agentv1.SendRequest{SessionId: session, Text: "CLOSE", RequestId: "close"}); err != nil {
		t.Fatal(err)
	}
	r.Until("the agent to close the view", func() bool {
		if told := model.Told(); len(told) > 1 && !strings.Contains(told[len(told)-1], "Closed the live view") {
			t.Fatalf("The tool said: %s", told[len(told)-1])
		}
		return r.Shows("The agent closed this")
	})
	r.Shot("hidden")
	r.TabTo("button", "Show it again")
	r.Keys("enter")
	r.Gone("The agent closed this")
	r.See("count ")
}

// TestOpensWhatItWasOpenedFor goes to the page as slash commands do.
func TestOpensWhatItWasOpenedFor(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		chat(t, conn, model, "Dev servers", command{text: "sleep 301"}, echo)
	}})
	r.See("sleep 301")
	id := process(t, r.Conn, echo.text).GetId()
	r.Act(func() { nav.Open("services", "") })
	r.See("Filter Services")
	r.Act(func() { nav.Open("jobs", "") })
	r.See("No background jobs")
	r.Keys("enter") // The empty list offers a way on.
	r.See("Filter Services")
	r.Act(func() { nav.Open("ps", id) })
	r.See("Type a line")
	r.See("shown as plain text")
	r.Until("the input to have the keyboard", func() bool { return r.Focused().Role() == "textbox" })
	r.Shot("full-wide")
	r.Keys("esc", "esc")
	r.Until("the list again", func() bool { return r.Shows("Filter Processes") })
}

// TestFirstProcessGetsTheKeyboard waits on the empty page while the agent starts something.
func TestFirstProcessGetsTheKeyboard(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { model.Connect(t, conn) }})
	r.See("No background processes")
	chat(t, r.Conn, model, "Dev servers", command{text: "sleep 301"})
	r.See("sleep 301")
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Processes" })
}

// TestLongCommandIsCopiedWhole copies a command that the page shows cut.
func TestLongCommandIsCopiedWhole(t *testing.T) {
	model := harness.NewModel(t)
	long := "echo " + strings.Repeat("word ", 60) + "\nsleep 300"
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		chat(t, conn, model, "Dev servers", command{text: long})
	}})
	r.See("Copy the command")
	r.Shot("long-command")
	r.Keys("y")
	r.Until("the command on the clipboard", func() bool {
		got, err := r.Terminal().ReadClipboard()
		return err == nil && got == long
	})
}

// TestOpensTheChatOfAProcess goes from a process to the conversation that started it.
func TestOpensTheChatOfAProcess(t *testing.T) {
	model, id := harness.NewModel(t), ""
	r := harness.Start(t, harness.Options{Places: []shell.Place{
		{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{{ID: "services", Title: "Services", View: running.View}}},
		{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Console: true, View: func(v shell.Visit) element.Node {
			return component.Text("Conversation " + v.Session)
		}}}}}, Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		id = chat(t, conn, model, "Dev servers", command{text: "sleep 301"})
	}})
	r.See("Open the chat")
	r.Keys("c")
	r.See("Conversation " + id)
}

// TestOutputIsSearched finds a line of the output, and leaves the search again.
func TestOutputIsSearched(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		chat(t, conn, model, "Dev servers", command{text: "seq 100 300; sleep 300"})
	}})
	r.See("seq 100 300")
	r.Keys("enter")
	r.See("\n  299")
	r.Until("the output to have the keyboard", func() bool { return r.Focus() == "log Output" })
	if r.Shows("\n  123") {
		t.Fatalf("The line to look for shows already:\n%s", r.Text())
	}
	r.Keys("f")
	r.See("Search the output")
	r.Keys("/")
	r.Type("123")
	r.Keys("enter")
	r.Until("the line that was looked for", func() bool { return r.Shows("\n  124") })
	r.Shot("search-small")
	r.Keys("f")
	r.Gone("Search the output")
}

func TestNothingRuns(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.See("No background processes")
	r.Shot("processes-none")
	r.Keys("enter")
	r.See("Filter Services")
}

// service returns a background service as the server gives it now.
func service(t *testing.T, conn link.Conn, title string) *runnerv1.Service {
	t.Helper()
	got, err := runnerv1connect.NewRunnerServiceClient(conn).Services(background(t), &runnerv1.ServicesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got.GetServices() {
		if s.GetTitle() == title {
			return s
		}
	}
	t.Fatalf("The server has no service %s.", title)
	return nil
}

// find filters the services to one and leaves the keyboard on the list.
func find(r *harness.Rig, words, only string) {
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Services" })
	r.Keys("/")
	r.Until("the filter to have the keyboard", func() bool { return r.Focus() != "listbox Services" })
	r.Type(words)
	r.Keys("enter")
	r.Gone(only)
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Services" })
}

const trim = "Memory trim" // A service that only gives memory back, so stopping it touches nothing.

func TestServiceIsStoppedStartedAndRestarted(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r := start(t, o)
			r.Keys("2")
			r.See("Filter Services")
			r.See(trim)
			r.Until("the services to run", func() bool { return r.Shows(" work") && !r.Shows("on their way") })
			r.Shot("services-" + name)
			find(r, "memory tr", "Chat apps")
			if name == "small" {
				r.Keys("enter")
				r.See("What it does")
				r.Shot("services-small-detail")
			}
			r.Keys("x")
			r.See("Stop Memory trim?")
			r.See("every icebath on this computer")
			r.Shot("service-question-" + name)
			r.Keys("enter")
			r.Gone("Stop Memory trim?")
			if !service(t, r.Conn, trim).GetWanted() {
				t.Fatal("The service stopped although the person said no.")
			}
			r.Keys("x")
			r.See("Stop Memory trim?")
			r.Keys("y")
			r.Until("the service to stop", func() bool { s := service(t, r.Conn, trim); return s.GetHeld() && !s.GetUp() })
			r.See("Stopped by user")
			r.See("Memory trim is stopping")
			r.Shot("service-stopped-" + name)
			r.Keys("s")
			r.Until("the service to start", func() bool { s := service(t, r.Conn, trim); return s.GetUp() && !s.GetHeld() })
			r.See("Restart")
			before := service(t, r.Conn, trim).GetStarts()
			r.Keys("r")
			r.Until("the service to start again", func() bool { s := service(t, r.Conn, trim); return s.GetUp() && s.GetStarts() > before })
			if name != "small" {
				r.See("Last end")
			}
			r.Keys("o")
			r.Until("the service to run once", func() bool { return service(t, r.Conn, trim).GetOnce() })
			r.See("It does not start again")
			r.Gone("Run once")
		})
	}
}

// TestUnitStartsWithAJob starts the local model server, which this computer has no engine for. The job says so where it was started, and
// is among the jobs.
func TestUnitStartsWithAJob(t *testing.T) {
	r := start(t, harness.Options{})
	r.Keys("2")
	r.See("Filter Services")
	find(r, "local model server", "Chat apps")
	r.Keys("end", "s")
	r.See("Local model server, failed")
	r.See("No llama.cpp engine is installed.")
	r.Shot("unit-job")
	r.Keys("3")
	r.See("Filter Jobs")
	r.See("No llama.cpp engine is installed.")
	r.Shot("jobs-wide")
}

// TestUnitThatIsRefusedSaysWhy turns the key proxy on without its program. It then needs the person, which the rail counts, and does not
// start.
func TestUnitThatIsRefusedSaysWhy(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Prepare = func(dir string, conn link.Conn) {
				// Turning the proxy on through the server installs its program first, so the settings file does it. Its keys come from a
				// store that does not exist, which is what the server refuses to start it for.
				file, err := os.OpenFile(filepath.Join(dir, "profiles", "default", "config.yaml"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
				if err != nil {
					t.Fatal(err)
				}
				_, err = file.WriteString("\nproxy:\n    enabled: true\n    enforce_on_docker: true\n    allow_env_fallback: false\n    credential_source: nowhere\n")
				if err := errors.Join(err, file.Close()); err != nil {
					t.Fatal(err)
				}
				// A change through the server has it read the file, and its services with it.
				if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "debug.lines", Value: "123"}); err != nil {
					t.Fatal(err)
				}
				for end := time.Now().Add(20 * time.Second); len(service(t, conn, "Key proxy").GetUnits()) == 0; time.Sleep(50 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("The key proxy is on, and the server lists no process for it.")
					}
				}
			}
			r := start(t, o)
			r.Keys("2")
			r.See("Needs attention")
			r.See("1 needs attention")
			if name == "wide" {
				r.Until("the rail to count it", func() bool {
					for _, row := range strings.Split(r.Text(), "\n") {
						if rail, _, _ := strings.Cut(row, "  Filter"); strings.Contains(rail[:min(len(rail), 40)], "Services") && strings.Contains(rail[:min(len(rail), 40)], "1") {
							return true
						}
					}
					return false
				})
			}
			r.Shot("needs-" + name)
			r.Keys("home", "s")
			r.See("Key proxy process")
			r.See("The key proxy did not start.")
			r.Shot("refused-" + name)
		})
	}
}
