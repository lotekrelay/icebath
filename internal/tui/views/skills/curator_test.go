package skills

import (
	"context"
	"testing"

	"github.com/lotekrelay/matrix/utility"

	curatorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

func TestCurator(t *testing.T) {
	env := kittest.Start(t, Views()...)
	made(t, env, "good-notes")
	w := open(t, env, "curator", "pin good-notes", wide)
	w.see("Marks")
	w.print()

	// The keys act on the row for the skill in the argument.
	w.Press("i")
	w.see("Pinned")
	w.see("Unpin")
	w.Press("i")
	w.gone("Unpin")
	w.Press("l")
	w.see("Unlock")
	w.Press("l")
	w.gone("Unlock")
	w.Press("a")
	w.see("curator manage good-notes")
	w.Press("y")
	w.see("Managed")
	w.print()

	// An archived skill can be restored from a snapshot.
	w.tab("Snapshots")
	w.see("There are no snapshots")
	w.Press("t")
	w.see("Shown in the list")
	w.Type("Before the test")
	w.Press("enter")
	w.see("Before the test")
	w.print()
	w.tab("Skills")
	w.see("Marks")
	w.Press("d")
	w.see("Archive good-notes?")
	w.Press("y")
	w.see("Restore")
	w.tab("Snapshots")
	w.see("Before the test")
	w.Press("c")
	w.see("Changes between")
	w.see("notes/good-notes/SK")
	w.print()
	w.Press("o")
	w.see("notes/good-notes")
	w.Press("down")
	w.Press("enter")
	w.see("to it are lost")
	w.Press("y")
	w.see("and the next snapshot")
	env.Back()
	w.see("Show changes")
	w.Press("d")
	w.see("Delete the snapshot")
	w.Press("y")
	w.see("Removed snapshot")
	left, err := curating(env).Snapshots(context.Background(), &curatorv1.SnapshotsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(left.GetSnapshots()) != 1 {
		t.Errorf("there are %d snapshots left, want 1", len(left.GetSnapshots()))
	}

	// The changes are recorded.
	w.tab("Changes")
	w.see("good-notes")
	w.print()

	// Skills can be cleared out by age.
	w.tab("Skills")
	w.see("Marks")
	w.Press("n")
	w.see("Days without use")
	w.press("Show skills")
	w.see("No skills have been unused")
	w.Press("o")
	w.see("Days since archived")
	w.Type("30")
	w.press("Show skills")
	w.see("No skills were archived")
	w.Press("h")
	w.see("never change a locked skill")
	w.print()
}

// TestRevert undoes a recorded change.
func TestRevert(t *testing.T) {
	env := kittest.Start(t, Views()...)
	made(t, env, "good-notes")
	if _, err := curating(env).Archive(context.Background(), &curatorv1.SkillRequest{Name: "good-notes"}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "curator", "changes good-notes", wide)
	w.see("Changes to good-notes")
	w.see("Undo this change")
	w.Press("z")
	w.see("to how it was before")
	w.Press("y")
	w.gone("to how it was before")
	w.see("Rolled back")
	w.print()
}

func TestCuratorRun(t *testing.T) {
	env := kittest.Start(t, Views()...)
	made(t, env, "good-notes")
	w := open(t, env, "curator", "runs", wide)
	w.see("The curator has not run yet")
	w.Press("v")
	w.see("Done in")
	w.print()
	w.press("Close")
	w.see("Preview")
	w.Press("g")
	w.see("you can undo the run")
	w.Press("y")
	w.see("Done in")
	w.press("Close")
	w.see("It ran")
	w.print()
	w.Press("p")
	w.see("Resume")
	w.Press("p")
	w.see("Pause")
	if len(w.Find(utility.Query{Role: "tab"})) != 4 {
		t.Error("the tabs are gone")
	}
}

func TestParseCurator(t *testing.T) {
	for arg, want := range map[string]curatorPlace{
		"":                   {Tab: tabTended},
		"lock pdf":           {Tab: tabTended, Ref: "pdf"},
		"pdf":                {Tab: tabTended, Ref: "pdf"},
		"undo a1":            {Tab: tabRuns, Ref: "a1"},
		"changes pdf":        {Tab: tabLedger, Skill: "pdf"},
		"revert a1":          {Tab: tabLedger, Ref: "a1"},
		"compare 2026-05":    {Tab: tabSnapshots, Ref: "2026-05", Compare: true},
		"rollback 2026-05 x": {Tab: tabSnapshots, Ref: "2026-05"},
		"prune 30":           {Tab: tabTended},
	} {
		if got := parseCurator(arg); got != want {
			t.Errorf("parseCurator(%q) = %+v, want %+v", arg, got, want)
		}
	}
}
