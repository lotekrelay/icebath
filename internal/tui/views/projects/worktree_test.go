package projects

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

func TestWorktrees(t *testing.T) {
	w := start(t, wide)
	folder := repo(t)
	const id = "20260101_100000_bbbbbb"
	w.talk(id, "Fix the greeting", folder, time.Now().Add(-time.Minute))
	w.env.Folder = folder
	w.open("worktree", "")
	w.see("no worktrees in its .worktrees folder")
	w.print("A repository without worktrees")
	w.tab("This session")
	w.see("The chat has no session yet")
	w.tab("Git list")
	w.see("[main]")

	// The first worktree has no owner.
	w.button("New worktree")
	w.see("Sets the folder and branch name")
	w.write("Name", "spare")
	w.button("Create")
	w.gone("Sets the folder and branch name")
	w.see("Worktree created")
	w.Press("esc")
	w.tab("Worktrees")
	w.see("spare")
	w.print("A worktree without an owner")

	// The session moves into the second worktree.
	w.chat(id, folder)
	w.open("worktree", "new greeting")
	w.see("Move the session into it")
	w.print("Choices for a new worktree")
	w.Press("enter")
	w.see("Sets the folder and branch name")
	w.button("Create")
	w.gone("Sets the folder and branch name")
	w.Press("esc")
	w.tab("This session")
	w.see("greeting")
	w.see("Nothing unsaved")
	w.print("The session's worktree")

	// The worktree has unsaved work, so the server keeps it and the client asks the user.
	tree := filepath.Join(folder, ".worktrees", "greeting")
	put(t, filepath.Join(tree, "notes.txt"), "Say good morning.\n")
	w.button("Reload")
	w.see("Uncommitted changes")
	w.pick("greeting  ", 40)
	w.see("Branched from")
	w.print("A worktree's page")
	w.Act(func() { w.env.Back() })
	w.see("Settle all")
	w.button("Settle all")
	w.see("All worktrees")
	w.print("The choices for each worktree")
	w.button("Settle")
	w.see("because it has unsaved work")
	w.print("The remaining worktrees")
	w.button("Cancel")
	w.gone("All worktrees")

	// An archived worktree can be restored.
	w.button("Settle")
	w.see("What should happen to greeting?")
	w.see("Archive it")
	w.Press("down")
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.gone("What should happen to greeting?")
	w.see("Worktree removed")
	w.Press("esc")
	w.see("Removed")
	w.tab("Archives")
	w.see("greeting")
	w.print("The archives")
	w.button("Restore")
	w.see("The full path for the restored folder")
	w.button("Restore")
	w.gone("The full path for the restored folder")
	w.see("Worktree restored")
	w.Press("esc")

	// A discarded worktree can be created again.
	w.tab("This session")
	w.see("Uncommitted changes")
	w.open("worktree", "finish discard")
	w.see("All worktrees")
	w.button("Settle")
	w.see("These worktrees are removed")
	w.Press("y")
	w.see("Worktrees settled")
	w.Press("esc")
	w.see("Removed")
	w.button("Recreate removed worktree")
	w.see("Nothing unsaved")

	// The other tabs show the branches and the worktrees elsewhere, and the cleanup starts with a preview.
	w.tab("Branches")
	w.see("main")
	w.print("The branches")
	w.tab("Elsewhere")
	w.see("outside its .worktrees folder")
	w.button("Clean up")
	w.see("Preview")
	w.print("The cleanup options")
	w.button("Preview")
	w.see("Nothing has changed yet")
	w.print("The cleanup preview")
	w.Act(func() { w.env.Back() })
	w.tab("This session")
	w.Resize(style.Size{W: 80, H: 24})
	w.print("A small window")
	w.Resize(wide)

	// The session moves into another worktree, and a cleanup runs.
	w.chat(id, tree)
	git(t, folder, "worktree", "add", "-q", "-b", "stale", filepath.Join(folder, ".worktrees", "stale"))
	w.button("Reload")
	w.tab("Worktrees")
	w.see("stale")
	w.print("The cleanup verdicts")
	w.Act(func() { w.Get(utility.Query{Role: "grid", Label: "Worktrees"}).Focus() })
	w.Press("home")
	for range 3 {
		if kittest.Shows(w.Harness, "Work here") {
			break
		}
		w.Press("down")
	}
	w.button("Work here")
	w.see("Move the chat's session")
	w.Press("y")
	w.see("Session moved")
	w.button("Clean up")
	w.see("Preview")
	w.button("Preview")
	w.see("Nothing has changed yet")
	w.print("The cleanup steps")
	if kittest.Shows(w.Harness, "Nothing to clean up") {
		t.Fatal("The cleanup does not remove the unused worktree.")
	}
	w.button("Clean up now")
	w.see("Run 1 cleanup step")
	w.Press("y")
	w.see("Done in")
	w.print("The cleanup's result")
}
