package ground_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1/checkpointsv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// TestWide runs the tests of a wide window, where a panel stands beside the conversation.
func TestWide(t *testing.T) {
	together(t, harness.Options{}, step{"prune", prune}, step{"context", contextAddsUp}, step{"usage", usage}, step{"stop all", stopAll}, step{"restore one file", restoreOneFile},
		step{"folder gone", folderGone}, step{"files", files}, step{"start elsewhere", startElsewhere}, step{"follow into a worktree", followIntoWorktree},
		step{"go back", goBack}, step{"busy", busy}, step{"copy", copyMessage}, step{"read from earlier", readFromEarlier})
}

// TestSmall runs the tests of a small window, where a panel takes the place of the conversation.
func TestSmall(t *testing.T) {
	together(t, harness.Options{Size: harness.Small}, step{"process", process}, step{"branch", branchFromEarlier}, step{"files not for reading", filesNotForReading}, step{"restore everything", restoreEverything},
		step{"commands", commands}, step{"follow the shell", followTheShell}, step{"tight", tight}, step{"never saved", neverSaved}, step{"checkpoints off", checkpointsOff})
}

// goBack goes back to an earlier message with the keyboard, changes it and sends it. Everything after it has to be gone.
func goBack(t *testing.T, r *rig) {
	r.say("alpha question")
	r.say("beta question")
	r.say("gamma question")
	id := r.id()
	r.open("alt+h", "Go back")
	r.See("alpha question")
	r.Keys("up", "e")
	r.See("1 later message of yours included")
	r.Shot("goback-question")
	r.Keys("esc")
	r.Gone("Go back to the message")
	if all := r.said(id); len(all) != 3 {
		t.Fatalf("Saying no changed the conversation: %q", all)
	}
	r.Keys("e")
	r.yes("Go back to the message")
	r.field()
	if all := r.said(id); len(all) != 3 {
		t.Fatalf("The conversation changed before anything was sent: %q", all)
	}
	r.Keys("end")
	r.Type(" changed")
	r.Keys("enter")
	r.works("the conversation to go on from there", func() bool { return slices.Equal(r.said(id), []string{"alpha question", "beta question changed"}) })
}

// branchFromEarlier branches from the second of three messages. The branch holds what came before, and its text waits in the field.
func branchFromEarlier(t *testing.T, r *rig) {
	r.say("alpha question")
	r.say("beta question")
	r.say("gamma question")
	first := r.id()
	r.open("alt+h", "Branch")
	r.See("alpha question")
	r.Keys("up", "b")
	r.Until("the branch on screen", func() bool { return r.id() != first && r.id() != "" })
	branch := r.id()
	if all := r.said(branch); !slices.Equal(all, []string{"alpha question"}) {
		t.Fatalf("The branch holds %q.", all)
	}
	r.Until("the text of the message in the field", func() bool {
		return strings.HasPrefix(r.Focus(), "textbox Message") && r.Shows("beta question") && !r.Shows("gamma question")
	})
	r.Keys("enter")
	r.works("the branch to go on", func() bool { return slices.Equal(r.said(branch), []string{"alpha question", "beta question"}) })
	if all := r.said(first); len(all) != 3 {
		t.Fatalf("The branch changed the first conversation: %q", all)
	}
}

// readFromEarlier jumps to a message of a long conversation and reads on in both directions.
func readFromEarlier(t *testing.T, r *rig) {
	// Ten questions make 52 messages, since the answer to one of them reads 16 files.
	for i := range 10 {
		answer := fmt.Sprintf("answer %02d", i)
		if i > 0 && i < 6 { // Long enough that a summary is shorter, and without spaces, since the model sends each word by itself.
			answer += strings.Repeat(",and,a,good,many,words,about,it", 60)
		}
		var turns []harness.Say
		if i == 3 {
			for n := range 16 {
				put(t, filepath.Join(r.project, fmt.Sprintf("step-%02d.md", n)), "A step.\n")
				turns = append(turns, harness.Say{Tool: "read", Args: map[string]any{"path": filepath.Join(r.project, fmt.Sprintf("step-%02d.md", n))}})
			}
		}
		r.model.On(fmt.Sprintf("question %02d", i), append(turns, harness.Say{Text: answer})...)
		r.say(fmt.Sprintf("question %02d", i))
	}
	r.open("alt+h", "Go back")
	r.See("question 09")
	r.Keys("/")
	r.Type("question 08")
	r.Keys("enter")
	r.See("1 match")
	r.Keys("enter")
	r.See("Messages 49 to 52 of 52")
	r.Keys("o")
	r.See("Messages 9 to 52 of 52")
	r.Shot("reader-older")
	r.Keys("o")
	r.See("Messages 1 to 52 of 52")
	r.Keys("home")
	r.See("question 00")
	r.Keys("esc")
	r.See("Go back")
	r.Keys("esc", "esc") // The first one clears the filter.
	r.Gone("Go back")
	r.Keys("alt+h")
	r.See("Go back")
	r.Keys("home", "enter")
	r.See("Messages 1 to 40 of 52")
	r.Keys("n")
	r.See("Messages 1 to 52 of 52")
	r.Keys("t")
	r.Until("the conversation at the message", func() bool { return r.chat().At.Message != 0 })

	// A summary takes the first messages from the model. The conversation cannot go back to them, and they can still be read and branched from.
	r.closed()
	r.Type("/compress")
	r.Keys("enter")
	r.works("the summary", func() bool { return r.chat().State().GetCompressions() > 0 && !r.chat().Busy() })
	first := r.id()

	// The summary was written by a helper, which Usage counts apart.
	r.open("alt+2", "Helpers, counted apart")
	r.Until("a line for each helper with what the server counted", func() bool { // One can still work while the panel is open.
		helpers := r.session().GetHelpers()
		for task, used := range helpers {
			name := strings.ReplaceAll(task, "_", " ")
			name = strings.ToUpper(name[:1]) + name[1:]
			if !r.holds(name, all(used)) || !r.holds(name, used.GetApiCalls()) {
				return false
			}
		}
		return len(helpers) > 0
	})
	r.Shot("usage-helpers")
	r.open("alt+h", "Go back")
	r.See("question 09")
	r.Keys("e") // The newest message is one the summary kept, so the conversation can go back to it.
	r.yes("Go back to the message")
	r.field()
	r.Keys("end")
	r.Type(" changed")
	r.Keys("enter")
	r.works("the conversation to go on from there", func() bool {
		all := r.said(first)
		return r.answered() && len(all) > 0 && all[len(all)-1] == "question 09 changed"
	})
	r.closed()
	r.open("alt+h", "Go back")
	r.Keys("home", "down", "down", "down") // The summary leaves the first messages as they are.
	r.See("Summarized since.")
	r.Shot("history-summarized")
	r.Keys("e")
	r.Advance(time.Second)
	if r.Shows("Go back to the message") {
		t.Error("The conversation offers to go back to a message that was summarized.")
	}
	r.Keys("b")
	r.Until("the branch on screen", func() bool { return r.id() != first && r.id() != "" })
	// The model of the branch reads the first ones alone, and the person sees every one.
	line, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Timeline(r.ctx(), &sessionsv1.TimelineRequest{Id: r.id()})
	if err != nil {
		t.Fatal(err)
	}
	all := slices.DeleteFunc(line.GetEntries(), (*sessionsv1.TimelineEntry).GetSummary)
	if len(all) != 3 || all[2].GetPreview() != "question 02" {
		t.Fatalf("The branch shows %v.", all)
	}
}

// copyMessage puts an earlier message on the clipboard.
func copyMessage(t *testing.T, r *rig) {
	r.say("alpha question")
	r.say("beta question")
	r.open("alt+h", "Go back")
	r.See("alpha question")
	r.Keys("up", "c")
	r.See("on the clipboard")
	if got, err := r.Terminal().ReadClipboard(); err != nil || got != "alpha question" {
		t.Fatalf("The clipboard holds %q, %v.", got, err)
	}
}

// edits has the model change main.go and add extra.go in two steps.
func (r *rig) edits() {
	r.T.Helper()
	r.model.On("Change the greeting", harness.Say{Tool: "patch", Args: map[string]any{"path": filepath.Join(r.project, "main.go"), "old_string": `println("one")`, "new_string": `println("two")`}},
		harness.Say{Tool: "write", Args: map[string]any{"path": filepath.Join(r.project, "extra.go"), "content": "package main\n\nvar extra = 1\n"}}, harness.Say{Text: "Both files are written."})
	r.say("Change the greeting")
	r.Until("the files", func() bool {
		return !missing(filepath.Join(r.project, "extra.go")) && holds(filepath.Join(r.project, "main.go"), "two")
	})
}

func (r *rig) checkpoints() []*checkpointsv1.Checkpoint {
	r.T.Helper()
	all, err := checkpointsv1connect.NewCheckpointServiceClient(r.Conn).List(r.ctx(), &checkpointsv1.ListRequest{SessionId: r.id()})
	if err != nil {
		r.T.Fatal(err)
	}
	return all.GetCheckpoints()
}

// oldest opens the first checkpoint of the conversation.
func (r *rig) oldest() {
	r.T.Helper()
	if r.chat().Panel != thread.History {
		r.Keys("alt+h")
	}
	r.See("Checkpoints")
	r.Keys("2")
	r.See("Before a session's first change")
	r.Keys("end", "enter")
	r.See("This file")
	r.See("main.go")
}

// restoreOneFile restores one of two files the model changed, and undoes it.
func restoreOneFile(t *testing.T, r *rig) {
	r.edits()
	main, extra := filepath.Join(r.project, "main.go"), filepath.Join(r.project, "extra.go")
	r.oldest()
	r.See("extra.go")
	r.Keys("end")
	r.See(`println("two")`)
	before := len(r.checkpoints())
	r.Keys("f")
	r.See("main.go goes back to how it was then.")
	r.Shot("restore-question")
	r.yes("Restore main.go?")
	r.See("Restored main.go to checkpoint")
	if text := got(t, main); !strings.Contains(text, `"one"`) {
		t.Fatalf("main.go was not restored:\n%s", text)
	}
	if missing(extra) {
		t.Fatal("Restoring one file deleted the other.")
	}
	if now := r.checkpoints(); len(now) <= before {
		t.Fatalf("The state before the restore was not saved: %d checkpoints, %d before.", len(now), before)
	}
	r.Shot("restored")
	r.Keys("u")
	r.yes("Undo the restore?")
	r.Until("the undo", func() bool { return holds(main, `"two"`) })

	// Someone else deletes every checkpoint while this one is open. The restore then says why it did nothing.
	r.Until("what changed since then", func() bool { return r.Shows(`println("two")`) && r.Shows("extra.go") })
	if _, err := checkpointsv1connect.NewCheckpointServiceClient(r.Conn).Clear(r.ctx(), &checkpointsv1.ClearRequest{}); err != nil {
		t.Fatal(err)
	}
	r.Keys("f")
	r.yes("Restore main.go?")
	r.Until("why nothing was restored", func() bool { return r.Shows("checkpoint") && r.Shows("✕") })
	r.Shot("restore-failed")
	if !holds(main, `"two"`) {
		t.Fatal("The failed restore changed main.go.")
	}
}

// restoreEverything restores the project. A file the person changed stays, until they ask for their own changes too.
func restoreEverything(t *testing.T, r *rig) {
	r.edits()
	main, extra, notes := filepath.Join(r.project, "main.go"), filepath.Join(r.project, "extra.go"), filepath.Join(r.project, "notes.md")
	put(t, notes, "# Notes\n\nMine.\n")
	r.oldest()
	r.Keys("a")
	r.See("Files that you changed yourself stay as they are.")
	r.yes("Restore the project?")
	r.See("Kept with your changes: notes.md")
	if text := got(t, main); !strings.Contains(text, `"one"`) || !missing(extra) {
		t.Fatalf("The project was not restored: extra.go is there: %v, main.go:\n%s", !missing(extra), text)
	}
	if text := got(t, notes); !strings.Contains(text, "Mine.") {
		t.Fatalf("The person's own change is gone:\n%s", text)
	}
	r.Keys("m")
	r.yes("Restore the project and your own changes?")
	r.Until("the notes as they were", func() bool { return holds(notes, "First line.") })
	r.See("The files are as they were at this checkpoint.")
}

// commands opens the panels with the commands of the server that ask for them, typed into the message field.
func commands(t *testing.T, r *rig) {
	r.edits()
	r.say("Thank you.")
	into := func(panel thread.Panel, line, text string) {
		t.Helper()
		r.closed()
		r.Type(line)
		r.Keys("enter")
		r.Until("the panel for "+line, func() bool { return r.chat().Panel == panel })
		r.See(text)
	}
	open := func(line, text string) { t.Helper(); into(thread.History, line, text) }
	into(thread.Context, "/context", "What fills it")
	into(thread.Context, "/size", "A new conversation here starts with")
	into(thread.Usage, "/usage", "Model calls")
	open("/history", "Go back")
	open("/rewind 2", "Messages ")
	r.Until("only what was said from the second message on", func() bool { return r.Shows("Thank you.") && !r.Shows("Both files are written.") })
	open("/rewind 1", "Both files are written.")
	open("/rollback", "Storage")
	open("/rollback list", "Storage")
	open("/rollback diff 1", "Before Write: extra.go")
	open("/rollback DIFF", "Before a session's first change")
	open("/rollback diff "+r.checkpoints()[1].GetShort(), r.checkpoints()[1].GetReason())

	// What a link or another page may ask for goes further than the command does.
	r.closed()
	r.show(thread.History, "2 main.go")
	r.Until("the file that was named", func() bool { return r.Shows(`println("two")`) })
	r.closed()
	r.show(thread.History, "diff 99999999")
	r.See("There is no checkpoint 99999999")
	r.closed()
	r.show(thread.History, "message 1")
	r.See("Messages 1 to ")
	r.closed()
	r.show(thread.History, "message 7")
	r.See("There is no message 7 of yours")
	r.closed()
	r.show(thread.History, "at:99999999")
	r.See("This message is no longer in the conversation.")
	r.closed()

	// A panel with nothing to show still takes the keyboard.
	r.anew(t)
	for _, p := range []thread.Panel{thread.Context, thread.Usage, thread.History, thread.Processes, thread.Folder} {
		r.show(p, "")
		r.Until("the keyboard in "+p.Title(), func() bool { return r.Focus() != "nothing" && !strings.HasPrefix(r.Focus(), "textbox Message") })
		r.closed()
	}

	// Without checkpoints the command says so in the panel as well.
	r.anew(t)
	r.say("Look at the project.")
	r.show(thread.History, "diff")
	r.See("No checkpoints yet")
	r.closed()
	r.show(thread.Processes, "")
	r.See("Nothing runs in the background")
	r.Until("the keyboard on the way to the others", func() bool { return strings.Contains(r.Focus(), "Every process") })
	r.Shot("processes-none")
}

// neverSaved works in the two folders the server saves no checkpoint of, the home folder of its account and the top of the file system, and
// changes a file in the first. The home folder is the one the harness made.
func neverSaved(t *testing.T, r *rig) {
	home := os.Getenv("HOME")
	if !strings.HasPrefix(home, os.TempDir()) {
		t.Fatalf("The home folder %s is not one of the harness.", home)
	}
	note := filepath.Join(home, "note.txt")
	r.model.On("Leave a note", harness.Say{Tool: "write", Args: map[string]any{"path": note, "content": "A note.\n"}}, harness.Say{Text: "It is there."})
	for _, c := range []struct{ folder, message, why, name string }{
		{home, "Leave a note", "no checkpoint of the home folder", "home"}, {"/", "Look around.", "no checkpoint of /,", "top"},
	} {
		t.Chdir(c.folder)
		r.project = c.folder
		r.begin()
		r.say(c.message)
		if at := r.workdir(); at != c.folder {
			t.Fatalf("The conversation works in %s.", at)
		}
		r.show(thread.History, "checkpoints")
		r.See("No checkpoints here")
		r.See(c.why)
		if r.Shows("No checkpoints yet") || len(r.checkpoints()) != 0 {
			t.Fatalf("There are %d checkpoints.\n%s", len(r.checkpoints()), r.Text())
		}
		r.Shot("checkpoints-" + c.name)
		r.Until("the keyboard on the way out", func() bool { return r.Focus() == "button Choose another folder" })
		r.Keys("enter")
		r.See("Change folder")
		r.closed()
	}
	if !holds(note, "A note.") {
		t.Fatal("The agent changed nothing.")
	}
}

// busy holds a reply, which nothing may be taken from under.
func busy(t *testing.T, r *rig) {
	r.edits()
	hold := make(chan struct{})
	r.model.On("Take your time", harness.Say{Text: "Finished.", Until: hold})
	r.Type("Take your time")
	r.Keys("enter")
	r.works("the reply to begin", func() bool { return r.chat().Busy() })
	r.open("alt+h", "Take your time")
	r.Keys("e")
	r.Advance(time.Second)
	if r.Shows("Go back to the message") {
		t.Error("A message can be taken back while its reply runs.")
	}
	r.oldest()
	r.Keys("a")
	r.Advance(time.Second)
	if r.Shows("Restore the project?") {
		t.Error("Files can be restored while a reply runs.")
	}
	close(hold)
	r.works("the reply to end", r.answered)
	r.Until("the restore to be possible", func() bool {
		r.Keys("a")
		return r.Shows("Restore the project?")
	})
	r.Keys("esc")
}
