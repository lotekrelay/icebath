package ground_test

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1/checkpointsv1connect"
	promptv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/prompt/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/prompt/v1/promptv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"

	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// contextAddsUp compares the parts on screen with the server's, and the parts with their sum.
func contextAddsUp(t *testing.T, r *rig) {
	r.say("Look at the project.")
	r.open("alt+1", "What fills it")
	view, err := agentv1connect.NewAgentServiceClient(r.Conn).ContextView(r.ctx(), &agentv1.ContextViewRequest{SessionId: r.id(), All: true})
	if err != nil {
		t.Fatal(err)
	}
	sum := int64(0)
	for _, part := range view.GetCategories() {
		sum += part.GetTokens()
		if !r.Shows(part.GetLabel()) {
			t.Errorf("The part %s does not show.", part.GetLabel())
		}
	}
	if sum != view.GetEstimatedTotal() {
		t.Errorf("The parts are %d tokens together, and the server says %d.", sum, view.GetEstimatedTotal())
	}
	r.See("AGENTS.md")
	r.See("read whole")
	r.See("ompaction threshold")
	// The window of the model has the server start summaries later than the setting says, until the setting itself is later.
	set := func(percent string) {
		t.Helper()
		if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(r.ctx(), &configv1.SetRequest{Key: "context.compression.threshold", Value: percent, Tag: "%"}); err != nil {
			t.Fatal(err)
		}
	}
	set("50")
	r.See("says 50%")
	r.See("The server starts later")
	r.Shot("context-start")
	r.Keys("t")
	r.See("Setting context.compression.threshold")
	r.Keys("esc")
	r.See("says 50%")
	set("85")
	r.See("(85%)")
	r.Gone("says ")
	set("50")
	r.See("says 50%")
	// The conversation says what a summary would do, and then summarizes with a focus.
	r.Keys("p")
	r.See("This is a preview, and nothing was changed.")
	r.Keys("f")
	r.Type("the greeting")
	r.Keys("enter")
	r.works("the server to answer the request for a summary", func() bool { return strings.Count(r.Text(), "notice: ") > 0 && !r.chat().Busy() })

	// The prompt of a new conversation is a step of the panel, with the server's numbers.
	r.Keys("esc")
	r.field()
	r.open("alt+1", "What fills it")
	r.Keys("n")
	r.See("A new conversation here starts with")
	size, err := promptv1connect.NewPromptServiceClient(r.Link.Client().Conn()).Size(r.ctx(), &promptv1.SizeRequest{Directory: r.project})
	if err != nil {
		t.Fatal(err)
	}
	r.See(" for " + strconv.FormatInt(size.GetTools(), 10) + " tools, for ")
	r.Keys("esc")
	r.See("What fills it")
	r.Until("the focus on the facts", func() bool { return strings.Contains(r.Focus(), "Context") })
}

// usage compares the count on screen with the server's, and asks for the limits of the account.
func usage(t *testing.T, r *rig) {
	r.say("Look at the project.")
	r.say("And once more.")
	r.open("alt+2", "Model calls")
	got, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Get(r.ctx(), &sessionsv1.GetRequest{Id: r.id()})
	if err != nil {
		t.Fatal(err)
	}
	used := got.GetSession().GetUsage()
	if used.GetApiCalls() != 2 || used.GetOutput() == 0 {
		t.Fatalf("The server counted %v.", used)
	}
	r.row("Read, new", used.GetInput())
	r.row("Written", used.GetOutput())
	r.row("Model calls", used.GetApiCalls())
	r.See("Not known")
	r.Keys("l")
	r.See("notice: ")
}

// followIntoWorktree has the shell settle in another worktree of the repository. The server moves the conversation there when the reply
// ends, and the panel that is open shows it.
func followIntoWorktree(t *testing.T, r *rig) {
	lane := filepath.Join(filepath.Dir(r.project), "lane")
	git(t, r.project, "worktree", "add", "-q", "-b", "lane", lane)
	r.say("Look at the project.")
	r.open("alt+4", "No command ran yet")
	r.closed()
	r.model.On("Go to the lane", harness.Say{Tool: "terminal", Args: map[string]any{"command": "cd ../lane"}}, harness.Say{Text: "Done."})
	r.say("Go to the lane")
	r.open("alt+4", "Nothing unsaved")
	r.See("This conversation worked in it before")
	if at := r.workdir(); at != lane {
		t.Fatalf("The conversation works in %s.", at)
	}
}

// workdir returns the folder the server has the conversation work in.
func (r *rig) workdir() string {
	r.T.Helper()
	done, err := agentv1connect.NewAgentServiceClient(r.Conn).Workdir(r.ctx(), &agentv1.WorkdirRequest{SessionId: r.id()})
	if err != nil {
		r.T.Fatal(err)
	}
	return done.GetDirectory()
}

// process follows a process that reads its input, answers it, and stops it.
func process(t *testing.T, r *rig) {
	r.model.On("Start the echo", harness.Say{Tool: "terminal", Args: map[string]any{"command": `echo ready $((40+2)); while read -r line; do echo "heard $line"; done; echo over; sleep 300`, "background": true, "pty": true}}, harness.Say{Text: "It runs."})
	r.say("Start the echo")
	r.open("alt+3", "ready 42") // The program writes the sum, and the command on screen does not hold it.
	r.Keys("i")
	r.Until("the field for its input", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
	r.Type("hello there")
	r.See("hello there")
	r.Keys("enter")
	r.See("heard hello there")
	r.Shot("process-input")
	r.TabTo("button", "End its input")
	r.Keys("enter")
	r.See("over")
	r.Keys("shift+tab", "shift+tab", "shift+tab")
	r.TabTo("button", "Stop")
	r.Keys("enter")
	r.yes("Stop this process?")
	r.See("stopped")
	list, err := terminalv1connect.NewProcessServiceClient(r.Conn).List(r.ctx(), &terminalv1.ListRequest{SessionId: r.id()})
	if err != nil {
		t.Fatal(err)
	}
	if p := list.GetProcesses()[0]; p.GetStatus() != "exited" || p.GetCompletionReason() != "killed" {
		t.Fatalf("The process is %s, %s.", p.GetStatus(), p.GetCompletionReason())
	}
	r.Keys("o")
	r.See("Every process of this server")
	r.Keys("esc")
	r.See("heard hello there") // Back in the panel.
}

// stopAll runs two processes, one of which fails, and stops what is left.
func stopAll(t *testing.T, r *rig) {
	r.model.On("Start both", harness.Say{Tool: "terminal", Args: map[string]any{"command": "echo broken $((40+2)); exit 3", "background": true}},
		harness.Say{Tool: "terminal", Args: map[string]any{"command": "echo waiting; sleep 300", "background": true}}, harness.Say{Text: "Done."})
	r.say("Start both")
	r.open("alt+3", "exit 3")
	r.See("waiting")
	r.Keys("a")
	r.yes("Stop everything that runs here?")
	r.See("Stopped 1 process.")
	r.See("stopped")
	r.Keys("down")
	r.See("broken 42")
}

// folderGone deletes the folder of a conversation and repairs it.
func folderGone(t *testing.T, r *rig) {
	work := filepath.Join(r.project, "docs")
	r.say("Look at the project.")
	r.open("alt+4", "Change folder")
	r.See("Repository")
	r.Keys("c")
	r.See("Use this folder")
	r.See("docs/")
	r.TabTo("listbox", "Folders")
	r.Keys("down", "enter")
	r.Until("the folder in the field", func() bool {
		return strings.Contains(r.Text(), "docs") && r.Shows("There is no folder") || r.Shows("up to")
	})
	r.Shot("picker")
	r.Keys("ctrl+s")
	r.Until("the conversation to move", func() bool { return r.workdir() == work })
	if err := os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	r.Keys("esc")
	r.field()
	r.open("alt+4", "no longer exists")
	r.Shot("folder-gone")
	r.Keys("r")
	r.Until("the repair", func() bool { return r.workdir() == r.project })
	r.See("so the session moved to")
}

// files reads, changes and renames a file, attaches it, and is refused over a newer version.
func files(t *testing.T, r *rig) {
	notes := filepath.Join(r.project, "notes.md")
	r.say("Look at the project.")
	r.open("alt+4", "Change folder")
	r.Keys("2")
	r.See("notes.md")
	r.Keys("end", "enter")
	r.See("First line.")
	r.Keys("e")
	r.Until("the editor", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
	r.Keys("ctrl+end")
	r.Type("Second line.")
	r.Shot("editor")
	r.Keys("ctrl+s")
	r.Until("the file to be saved", func() bool { return holds(notes, "First line.\nSecond line.") })
	r.See("Saved")

	// Someone else changes the file while the person writes on.
	r.Type(" Third.")
	time.Sleep(20 * time.Millisecond)
	put(t, notes, "# Theirs\n")
	r.Keys("ctrl+s")
	r.See("The file changed since you opened it")
	r.Shot("stale")
	if text := got(t, notes); text != "# Theirs\n" {
		t.Fatalf("The newer version was overwritten:\n%s", text)
	}
	r.Keys("esc")
	r.See("your changes are not saved")
	r.Keys("d")
	r.See("Theirs")
	r.Gone("Second line.")

	r.Keys("r")
	r.Until("the field for the name", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
	r.Keys("ctrl+e", "ctrl+u")
	r.Type("main.go")
	r.Keys("enter")
	r.Until("the refusal to replace another file", func() bool { return r.Shows("already") && r.Shows("New name") })
	r.Shot("rename-refused")
	r.Keys("ctrl+e", "ctrl+u")
	r.Type("diary.md")
	r.Keys("enter")
	r.Until("the new name", func() bool { return missing(notes) && !missing(filepath.Join(r.project, "diary.md")) })
	r.Until("the file under its new name", func() bool { return !r.Shows("New name") && r.Shows("diary.md") && r.Shows("Theirs") })
	r.Keys("a")
	r.See("@file:")
	r.field()
	r.closed()
	r.show(thread.Folder, "files")
	r.See("docs/")
	r.TabTo("listbox", "Files")
	r.Keys("home", "a")
	r.See("@folder:")
}

// filesNotForReading opens a binary and a large file, which are named and not shown.
func filesNotForReading(t *testing.T, r *rig) {
	put(t, filepath.Join(r.project, "zz-picture.bin"), "\x00\x01\x02")
	put(t, filepath.Join(r.project, "zzz-long.txt"), strings.Repeat("a long line of text\n", 200_000))
	put(t, filepath.Join(r.project, "zzzz-windows.txt"), "one\r\ntwo\r\n")
	r.open("alt+4", "Repository")
	r.Keys("2")
	r.See("zzzz-windows.txt")
	r.Keys("end", "enter")
	r.See("two")
	r.Keys("e")
	r.Until("the editor", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
	r.Keys("ctrl+end")
	r.Type("three")
	r.Keys("ctrl+s")
	r.Until("the line ends to stay", func() bool { return holds(filepath.Join(r.project, "zzzz-windows.txt"), "one\r\ntwo\r\nthree") })
	r.Keys("esc", "esc")
	r.See("zzz-long.txt")
	r.Keys("up", "enter")
	r.See("too large to show whole")
	r.Keys("b")
	r.See("a long line of text")
	r.Keys("esc", "up", "enter")
	r.See("This file is binary")

	// A file that went away meanwhile is an error with a way to try again.
	r.closed()
	r.show(thread.Folder, "file:"+filepath.Join(r.project, "never.txt"))
	r.See("Try again")
	put(t, filepath.Join(r.project, "never.txt"), "It came after all.\n")
	r.TabTo("button", "Try again")
	r.Keys("enter")
	r.See("It came after all.")
}

// prune clears out the checkpoints of a project whose folder is gone, after a dry run and only once it is ticked, and then all.
func prune(t *testing.T, r *rig) {
	r.edits()
	stored := func() []string {
		all, err := checkpointsv1connect.NewCheckpointServiceClient(r.Conn).Status(r.ctx(), &checkpointsv1.StatusRequest{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range all.GetProjects() {
			out = append(out, p.GetWorkdir())
		}
		return out
	}
	if err := os.Rename(r.project, r.project+"-away"); err != nil {
		t.Fatal(err)
	}
	r.open("alt+h", "Checkpoints")
	r.Keys("2")
	r.See("Storage")
	r.Keys("s")
	r.See("Projects whose folder is gone")
	r.See("Nothing goes right now.")
	r.Shot("prune-missing")
	r.TabTo("checkbox", "site, 2 checkpoints")
	r.Keys("space")
	r.See("Every checkpoint of these goes:")
	if all := stored(); !slices.Contains(all, r.project) {
		t.Fatalf("The dry run deleted something: %q", all)
	}
	r.Shot("prune-ticked")
	r.Keys("o")
	r.yes("Clear out old checkpoints?")
	r.See("1 project cleared out.")
	if all := stored(); slices.Contains(all, r.project) {
		t.Fatalf("The store still has %q.", all)
	}
	r.Keys("x")
	r.yes("Delete every checkpoint?")
	r.See("Freed")
	r.Until("the store to be empty", func() bool { return len(stored()) == 0 })
}

// checkpointsOff turns the checkpoints on where they are off.
func checkpointsOff(t *testing.T, r *rig) {
	if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(t.Context(), &configv1.SetRequest{Key: "tools.checkpoints.enabled", Value: "false", Consented: true}); err != nil {
		t.Fatal(err)
	}
	r.say("Look at the project.")
	r.open("alt+h", "Checkpoints")
	r.Keys("2")
	r.See("Checkpoints are off")
	r.Shot("checkpoints-off")
	r.Keys("a")
	r.See("No checkpoints yet")
	all, err := checkpointsv1connect.NewCheckpointServiceClient(r.Conn).List(r.ctx(), &checkpointsv1.ListRequest{SessionId: r.id()})
	if err != nil || !all.GetEnabled() {
		t.Fatalf("The checkpoints are not on: %v", err)
	}
}

// startElsewhere starts a conversation in a picked folder, in a worktree of its own with a name, under a title.
func startElsewhere(t *testing.T, r *rig) {
	other := filepath.Join(t.TempDir(), "other")
	put(t, filepath.Join(other, "a.txt"), "a\n")
	git(t, other, "init", "-q", "-b", "trunk")
	git(t, other, "add", ".")
	git(t, other, "commit", "-q", "-m", "first")
	r.See("on main")
	r.Keys("shift+tab", "shift+tab", "shift+tab")
	r.Until("the folder to have the focus", func() bool { return strings.Contains(r.Focus(), "site") })
	r.Keys("enter")
	r.See("Use this folder")
	r.Keys("ctrl+e", "ctrl+u")
	r.Type(other + "-not")
	r.Keys("enter")
	r.See("Try again") // There is no such folder, and the path stays to be corrected.
	r.Shot("picker-missing")
	r.TabTo("textbox", "Folder")
	r.Keys("ctrl+e", "ctrl+u")
	r.Type(other)
	r.Keys("enter")
	r.Until("the folder to be listed", func() bool { return r.Shows("up to") })
	r.Keys("enter")
	r.See("on trunk")
	r.TabTo("button", "Worktree: as set")
	r.Keys("enter")
	r.See("One of its own")
	r.Keys("down")
	r.See("Name of the worktree")
	r.Shot("where-worktree")
	r.Keys("tab")
	r.Type("sidework")
	r.Keys("enter")
	r.See("Worktree: sidework")
	r.TabTo("button", "Title: automatic")
	r.Keys("enter")
	r.Type("Side work")
	r.Keys("enter")
	r.See("Title: Side work")
	r.Shot("where-set")
	r.TabTo("textbox", "Message")
	r.say("Begin.")
	s := r.session()
	if s.GetTitle() != "Side work" || !strings.HasPrefix(s.GetDirectory(), other) || s.GetWorktree().GetPath() == "" || !strings.Contains(s.GetWorktree().GetBranch(), "sidework") {
		t.Fatalf("The conversation %q started in %s with the worktree %v.", s.GetTitle(), s.GetDirectory(), s.GetWorktree())
	}
	r.open("alt+4", "sidework")
	r.See("Made for this conversation")
}

// followTheShell has the shell leave the folder. The panel says so, and following it into a plain folder is refused in the server's
// words, since only another worktree of the repository takes the conversation along.
func followTheShell(t *testing.T, r *rig) {
	r.model.On("Go to the docs", harness.Say{Tool: "terminal", Args: map[string]any{"command": "cd docs"}}, harness.Say{Text: "Done."})
	r.say("Go to the docs")
	r.open("alt+4", "Follow the shell")
	r.Keys("f")
	r.See("Commands run in ")
	done, err := agentv1connect.NewAgentServiceClient(r.Conn).Workdir(r.ctx(), &agentv1.WorkdirRequest{SessionId: r.id()})
	if err != nil || done.GetDirectory() != r.project {
		t.Fatalf("The conversation moved to %s, %v.", done.GetDirectory(), err)
	}
}

// tight opens the panels in the smallest windows. What can be done has to stay on screen.
func tight(t *testing.T, r *rig) {
	defer r.Resize(harness.Small)
	for _, size := range []style.Size{{W: 80, H: 15}, {W: 50, H: 24}} {
		r.Resize(size)
		r.anew(t)
		name := "tight-" + strconv.Itoa(size.W)
		if size.H < 20 {
			r.Advance(time.Second)
			if r.Shows("on main") {
				t.Errorf("The line about the start takes a row of a window with %d.", size.H)
			}
		} else {
			r.See("on main  Worktree  Title")
		}
		r.Shot(name + "-where")
		r.edits()
		r.open("alt+1", "tokens, ")
		r.Shot(name + "-context")
		r.open("alt+h", "Go back")
		r.See("Change the greeting")
		r.Shot(name + "-history")
		r.oldest()
		r.Shot(name + "-checkpoint")
		r.closed()
		r.open("alt+4", "Change folder")
		r.Keys("2")
		r.See("main.go")
		r.Keys("end", "enter")
		r.See("Edit")
		r.Shot(name + "-file")
	}
}
