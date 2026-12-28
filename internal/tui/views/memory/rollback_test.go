package memory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// changed starts a session in a new project, waits until the agent has changed a file there, and opens the session in the chat. It
// returns the project folder.
func changed(t *testing.T, env *kit.Env) string {
	t.Helper()
	folder := filepath.Join(t.TempDir(), "project")
	// An empty parent folder looks like a disconnected drive, so the project gets a file next to it.
	put(t, filepath.Join(filepath.Dir(folder), "beside.txt"), "")
	put(t, filepath.Join(folder, "go.mod"), "module example.com/project\n")
	put(t, filepath.Join(folder, "notes.txt"), "one\ntwo\nthree\n")
	notes := filepath.Join(folder, "notes.txt")
	kittest.Model(t, env, func(a kittest.Asked) kittest.Reply {
		// The agent must read a file before it can write to it.
		results := 0
		for _, m := range a.Messages {
			if m["role"] == "tool" {
				results++
			}
		}
		switch results {
		case 0:
			args, _ := json.Marshal(map[string]string{"path": notes})
			return kittest.Reply{Tool: "read_file", Args: string(args)}
		case 1:
			args, _ := json.Marshal(map[string]string{"path": notes, "content": "one\n2\nthree\nfour\n"})
			return kittest.Reply{Tool: "write_file", Args: string(args)}
		}
		return kittest.Reply{Text: "It is written."}
	})
	sent, err := agentv1connect.NewAgentServiceClient(env.Conn()).Send(context.Background(), &agentv1.SendRequest{
		Text: "Change the notes.", Yolo: true, Start: &agentv1.NewSession{Directory: folder, Title: "Notes"},
	})
	if err != nil {
		t.Fatal(err)
	}
	env.SetSession(kit.Session{ID: sent.GetSessionId(), Profile: sent.GetProfile(), Folder: folder, Title: "Notes"})
	for end := time.Now().Add(30 * time.Second); read(t, folder, "notes.txt") != "one\n2\nthree\nfour\n"; {
		if time.Now().After(end) {
			t.Fatal("the agent has not written the file")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return folder
}

// read returns the content of a file in a folder, or an empty string if the file does not exist.
func read(t *testing.T, folder, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(folder, name))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func TestRollback(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "rollback", "", wide)
	w.see("The chat has no session yet")

	folder := changed(t, env)
	put(t, filepath.Join(folder, "extra.txt"), "mine\n")
	w = open(t, env, "rollback", "", wide)
	w.see("Before a session's first change")
	w.print("The checkpoints")

	w.Press("v")
	w.see("extra.txt")
	w.see("notes.txt")
	w.print("The changes since a checkpoint")
	w.Press("b")
	w.see("Also undo my own changes")
	w.see("extra.txt is deleted")
	w.print("The question before a restore")
	w.click("button", "Restore")
	w.see("The files were restored to checkpoint")
	w.print("After the restore")
	if got := read(t, folder, "notes.txt"); got != "one\ntwo\nthree\n" {
		t.Fatalf("notes.txt = %q after the restore", got)
	}
	if read(t, folder, "extra.txt") == "" {
		t.Fatal("the restore deleted the user's own file")
	}
	w.click("button", "Undo")
	w.gone("Left alone")
	w.see("The files were restored to checkpoint")
	if got := read(t, folder, "notes.txt"); got != "one\n2\nthree\nfour\n" {
		t.Fatalf("notes.txt = %q after the undo", got)
	}
	w.click("button", "Close")
	w.gone("The files were restored to checkpoint")

	// The argument opens the page with all changes, and the test restores a single file there.
	w = open(t, env, "rollback", "diff", narrow)
	w.see("notes.txt")
	w.print("All changes in a small terminal")
	w.Press("down")
	w.Press("f")
	w.see("including your own")
	w.see("The restore makes these changes.")
	w.print("The question before restoring one file")
	w.click("button", "Restore")
	w.see("was restored to checkpoint")
	w.click("button", "Close")
}

func TestStorage(t *testing.T) {
	env := kittest.Start(t, Views()...)
	folder := changed(t, env)
	w := open(t, env, "checkpoints", "", wide)
	w.see("Found")
	w.print("The storage")

	w.Press("p")
	w.see("Nothing would be deleted.")
	w.write("Keep at most", "x")
	w.see("Enter a whole number")
	w.Press("backspace")
	w.Type("0")
	w.see("there is no size") // The dialog wraps the line after this.
	w.Press("esc")
	w.gone("Keep at most")

	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	w.quiet()
	w.Press("r")
	w.see("Missing")
	w.Press("p")
	w.see("Projects with missing folders")
	w.Click(w.Find(checkboxes)[0])
	w.see("Checkpoints for 1 project will be deleted")
	w.print("A cleanup with a missing project")
	w.click("button", "Clean up")
	w.see("No checkpoints are stored")

}

func TestDeleteAll(t *testing.T) {
	env := kittest.Start(t, Views()...)
	folder := changed(t, env)
	w := open(t, env, "rollback", "status", wide)
	w.see("Found")
	w.click("button", "Delete all")
	w.see("Delete every checkpoint in the profile")
	w.Press("y")
	w.see("No checkpoints are stored")
	if read(t, folder, "notes.txt") == "" {
		t.Error("deleting the checkpoints also deleted the files")
	}
}

func TestFilesOf(t *testing.T) {
	const (
		head = toolsv1.DiffLineKind_DIFF_LINE_KIND_HEADER
		hunk = toolsv1.DiffLineKind_DIFF_LINE_KIND_HUNK
		add  = toolsv1.DiffLineKind_DIFF_LINE_KIND_ADDED
		gone = toolsv1.DiffLineKind_DIFF_LINE_KIND_REMOVED
	)
	r := &checkpointsv1.DiffResponse{}
	for _, l := range []struct {
		kind toolsv1.DiffLineKind
		text string
	}{
		{head, "diff --git a/a b.txt b/a b.txt"}, {head, "--- a/a b.txt\t"}, {head, "+++ b/a b.txt\t"}, {hunk, "@@ -1,2 +1 @@"},
		{gone, "--- a/fake"}, {gone, "-x"}, {add, "+++ b/fake"},
		{head, "diff --git a/new.txt b/new.txt"}, {head, "new file mode 100644"}, {head, "--- /dev/null"}, {head, "+++ b/new.txt"},
		{hunk, "@@ -0,0 +1 @@"}, {add, "+new"},
		{head, "diff --git a/old.txt b/moved.txt"}, {head, "similarity index 100%"}, {head, "rename from old.txt"}, {head, "rename to moved.txt"},
		{head, `diff --git "a/\303\244.txt" "b/\303\244.txt"`}, {head, "deleted file mode 100644"},
		{head, `--- "a/\303\244.txt"`}, {head, "+++ /dev/null"},
	} {
		r.Lines = append(r.Lines, &toolsv1.DiffLine{Kind: l.kind, Text: l.text})
	}
	want := []fileChange{
		{path: "a b.txt", added: 1, removed: 2}, {path: "new.txt", made: true, added: 1},
		{path: "moved.txt", was: "old.txt"}, {path: "ä.txt", gone: true},
	}
	got := filesOf(r)
	if len(got) != len(want) {
		t.Fatalf("filesOf = %+v, want %d files", got, len(want))
	}
	for i := range got {
		got[i].patch = ""
		if got[i] != want[i] {
			t.Errorf("file %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if got := filesOf(&checkpointsv1.DiffResponse{Diff: "diff --git a/p.png b/p.png\nindex 1..2 100644\nBinary files a/p.png and b/p.png differ\n"}); len(got) != 1 ||
		got[0].path != "p.png" {
		t.Errorf("filesOf(binary) = %+v, want p.png", got)
	}
	if got := filesOf(&checkpointsv1.DiffResponse{}); len(got) != 0 {
		t.Errorf("filesOf(nothing) = %+v, want an empty list", got)
	}
}
