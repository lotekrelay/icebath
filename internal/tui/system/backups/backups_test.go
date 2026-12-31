package backups_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1/migratev1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/system/backups"
)

func TestMain(m *testing.M) { harness.Main(m) }

func start(t *testing.T, o harness.Options) *harness.Rig {
	t.Helper()
	o.Places = []shell.Place{{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{{ID: "backups", Title: "Backups", View: backups.View}}}}
	r := harness.Start(t, o)
	settled(r)
	return r
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func archives(t *testing.T, r *harness.Rig) []*backupv1.Archive {
	t.Helper()
	all, err := backupv1connect.NewBackupServiceClient(r.Conn).Archives(background(t), &backupv1.ArchivesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return all.GetArchives()
}

func snapshots(t *testing.T, r *harness.Rig) []*backupv1.Snapshot {
	t.Helper()
	all, err := backupv1connect.NewBackupServiceClient(r.Conn).Snapshots(background(t), &backupv1.SnapshotsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return all.GetSnapshots()
}

// soul returns the path of the default profile's notes, which the tests change to see whether a restore put them back.
func soul(t *testing.T, dir string) string {
	return filepath.Join(dir, "profiles", "default", "SOUL.md")
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(path string) string {
	text, _ := os.ReadFile(path)
	return string(text)
}

// settled waits until the server wrote the tables of its databases, which it does some moments after it starts. Before that, its own check
// calls them damaged, and a backup holds the empty files.
func settled(r *harness.Rig) {
	r.T.Helper()
	r.Until("the server to finish its databases", func() bool {
		info, err := os.Stat(filepath.Join(r.Dir, "bots", "bots.db-wal"))
		if err != nil || info.Size() == 0 {
			return false
		}
		check, err := backupv1connect.NewBackupServiceClient(r.Conn).Check(background(r.T), &backupv1.CheckRequest{})
		if err != nil {
			r.T.Fatal(err)
		}
		defer check.Close()
		for {
			m, err := check.Receive()
			if err != nil {
				return false
			}
			if m.GetDone() != nil {
				return len(m.GetDone().GetDamage()) == 0
			}
		}
	})
}

// restore presses Restore in the open dialog and answers both questions. The second one comes because the connection that reads the server
// back in these tests is a window of another client with the profile open.
func restore(r *harness.Rig) {
	r.See("Profiles")
	r.TabTo("button", "Restore")
	r.Keys("enter")
	r.See("This replaces every profile")
	r.Keys("y")
	r.See("Nothing was restored.")
	r.See("window of another client")
	r.Keys("t")
	r.See("Cancel")
	r.Keys("y")
	r.See("files were restored")
}

// create makes a backup through the page and waits for its archive.
func create(t *testing.T, r *harness.Rig) *backupv1.Archive {
	t.Helper()
	before := len(archives(t, r))
	r.Keys("n")
	r.See("It will hold")
	r.TabTo("button", "Create")
	r.Keys("enter")
	r.See("The backup is complete")
	r.See("signed")
	all := archives(t, r)
	if len(all) != before+1 {
		t.Fatalf("The server has %d archives after the page said that the backup is complete, not %d.", len(all), before+1)
	}
	if _, err := os.Stat(all[0].GetPath()); err != nil {
		t.Fatal("The archive the page names is not there: ", err)
	}
	return all[0]
}

func TestBackupIsCreatedVerifiedAndRestored(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r := start(t, o)
			write(t, soul(t, r.Dir), "The first words.")
			r.See("No backups")
			r.Shot("empty-" + name)
			r.Keys("n")
			r.See("It will hold")
			r.Shot("create-" + name)
			r.Keys("esc")
			r.Gone("It will hold")
			create(t, r)
			r.Until("the first backup to have the keyboard", func() bool { return r.Focus() == "listbox Archives" })
			r.Shot("created-" + name)
			if name == "small" {
				r.TabTo("listbox", "Archives")
				r.Keys("enter")
				r.See("Signed by this installation.")
				r.Shot("detail-" + name)
			}
			r.Keys("v")
			r.See("Every file is intact.")

			write(t, soul(t, r.Dir), "Other words.")
			before := len(snapshots(t, r))
			r.Keys("r")
			r.TabTo("button", "Restore")
			r.Shot("restore-" + name)
			r.Keys("enter")
			r.See("This replaces every profile")
			r.Shot("restore-question-" + name)
			// Enter alone answers with what the question starts on, which restores nothing.
			r.Keys("enter")
			r.Gone("This replaces every profile")
			if got := read(soul(t, r.Dir)); got != "Other words." {
				t.Fatalf("A stray Enter restored the backup: %q", got)
			}
			r.Keys("r")
			restore(r)
			r.Shot("restored-" + name)
			if got := read(soul(t, r.Dir)); got != "The first words." {
				t.Fatalf("The file holds %q after the restore.\n%s", got, r.Text())
			}
			if now := len(snapshots(t, r)); now != before+1 {
				t.Fatalf("There are %d snapshots after the restore, not %d.", now, before+1)
			}
			r.See(snapshots(t, r)[0].GetId()[:15]) // The page names the snapshot that undoes the restore.
		})
	}
}

func TestBackupIsSavedHereSentAndRestoredFromThere(t *testing.T) {
	r := start(t, harness.Options{})
	write(t, soul(t, r.Dir), "The first words.")
	made := create(t, r)
	folder := t.TempDir()
	r.Keys("s")
	r.See("Save on this computer")
	r.Type(filepath.Join(folder, "mine.zip"))
	r.Shot("save")
	r.Keys("enter")
	r.See("The backup is on this computer")
	info, err := os.Stat(filepath.Join(folder, "mine.zip"))
	if err != nil || info.Size() != made.GetSize() || info.Mode().Perm() != 0o600 {
		t.Fatalf("The saved file is %v with the error %v, and the archive has %d bytes.", info, err, made.GetSize())
	}
	// The same file again is refused, and stays.
	r.Keys("s")
	r.See("Save on this computer")
	r.Type(filepath.Join(folder, "mine.zip"))
	r.Keys("enter")
	r.See("already exists")

	r.TabTo("listbox", "Archives")
	r.Keys("d")
	r.See("Delete " + made.GetName())
	r.Keys("y")
	r.Until("the archive to go", func() bool { return len(archives(t, r)) == 0 })
	r.See("No backups")

	write(t, soul(t, r.Dir), "Other words.")
	r.Keys("o")
	r.See("Backup file")
	r.Type(filepath.Join(folder, "none.zip"))
	r.Keys("enter")
	r.See("There is no such file")
	r.Shot("send-no-file")
	for range "none.zip" {
		r.Keys("backspace")
	}
	r.Type("mine.zip")
	r.Keys("enter")
	r.See("keeps it for an hour")
	r.TabTo("button", "Restore what was sent")
	r.Keys("enter")
	restore(r)
	if got := read(soul(t, r.Dir)); got != "The first words." {
		t.Fatalf("The file holds %q after the restore.\n%s", got, r.Text())
	}
}

// TestStrangerIsTrustedFirst restores a backup of another installation, which stops until the person trusts it.
func TestStrangerIsTrustedFirst(t *testing.T) {
	file := filepath.Join(t.TempDir(), "elsewhere.zip")
	t.Run("elsewhere", func(t *testing.T) { // Its server ends with it, since one process runs one server.
		other := start(t, harness.Options{})
		write(t, soul(t, other.Dir), "Words from elsewhere.")
		write(t, file, read(create(t, other).GetPath()))
	})
	r := start(t, harness.Options{})
	write(t, soul(t, r.Dir), "Words from here.")
	r.See("No backups")
	r.Keys("o")
	r.See("Backup file")
	r.Type(file)
	r.Keys("enter")
	r.See("does not know")
	r.TabTo("button", "Restore what was sent")
	r.Keys("enter")
	r.See("Profiles")
	r.TabTo("button", "Restore")
	r.Keys("enter")
	r.See("This replaces every profile")
	r.Keys("y")
	r.See("Nothing was restored.")
	r.Shot("untrusted")
	if got := read(soul(t, r.Dir)); got != "Words from here." {
		t.Fatalf("A backup nobody trusts was restored: %q", got)
	}
	r.Keys("t")
	r.See("Cancel")
	r.Shot("untrusted-question")
	r.Keys("y")
	r.See("window of another client")
	r.Keys("t")
	r.See("Cancel")
	r.Keys("y")
	r.See("files were restored")
	if got := read(soul(t, r.Dir)); got != "Words from elsewhere." {
		t.Fatalf("The file holds %q after the trusted restore.\n%s", got, r.Text())
	}
}

func TestDamagedBackupFails(t *testing.T) {
	r := start(t, harness.Options{})
	made := create(t, r)
	data := []byte(read(made.GetPath()))
	for i := len(data) / 3; i < len(data)/3+2000; i++ {
		data[i] ^= 0xff
	}
	write(t, made.GetPath(), string(data))
	r.Keys("v")
	r.Until("the verification to fail", func() bool { return r.Shows("This backup is damaged.") || r.Shows("✕") })
	r.Until("the list to say it too", func() bool { return !r.Shows("made by hand      signed") })
	r.Shot("damaged")
	if r.Shows("Every file is intact.") {
		t.Fatalf("A damaged backup passed:\n%s", r.Text())
	}
}

func TestOldArchivesAreNamedBeforeTheyGo(t *testing.T) {
	r := start(t, harness.Options{})
	create(t, r)
	time.Sleep(1100 * time.Millisecond) // The name of an archive holds the second it was made in.
	r.Keys("n")
	r.See("It will hold")
	r.TabTo("button", "Create")
	r.Keys("enter")
	r.Until("a second archive", func() bool { return len(archives(t, r)) == 2 })
	newest := archives(t, r)[0].GetPath()
	r.See("Delete old ones")
	r.Keys("p")
	r.See("Nothing goes with that number.")
	r.Keys("backspace")
	r.Type("1")
	r.See("One archive is deleted for good")
	r.Shot("keep")
	r.TabTo("button", "Delete them")
	r.Keys("enter")
	r.Until("the old archive to go", func() bool { return len(archives(t, r)) == 1 })
	if left := archives(t, r)[0].GetPath(); left != newest {
		t.Fatalf("%s is left, not the newest one, %s.", left, newest)
	}
}

func TestSnapshots(t *testing.T) {
	r := start(t, harness.Options{})
	write(t, soul(t, r.Dir), "The first words.")
	r.Keys("2")
	r.See("No snapshots")
	r.Keys("n")
	r.See("Label")
	r.Type("before the change")
	r.Keys("enter")
	r.See("The snapshot holds")
	r.See("before the change")
	r.Until("the first snapshot to have the keyboard", func() bool { return r.Focus() == "listbox Snapshots" })
	r.Shot("snapshots")
	if all := snapshots(t, r); len(all) != 1 || all[0].GetLabel() != "before the change" {
		t.Fatalf("The server has the snapshots %v.", all)
	}
	write(t, soul(t, r.Dir), "Other words.")
	r.TabTo("listbox", "Snapshots")
	r.Keys("v")
	r.See("Every file is intact.")
	r.Keys("r")
	restore(r)
	if got := read(soul(t, r.Dir)); got != "The first words." {
		t.Fatalf("The file holds %q after the restore.\n%s", got, r.Text())
	}
	r.Until("the snapshot of the restore", func() bool { return len(snapshots(t, r)) == 2 })
	r.See("Delete old ones")
	r.Keys("p")
	r.See("Keep the newest")
	r.Keys("backspace")
	r.Type("1")
	r.See("One snapshot is deleted for good")
	r.TabTo("button", "Delete them")
	r.Keys("enter")
	r.Until("one snapshot to go", func() bool { return len(snapshots(t, r)) == 1 })
	r.TabTo("listbox", "Snapshots")
	r.Keys("d")
	r.See("can no longer undo")
	r.Keys("y")
	r.Until("the last snapshot to go", func() bool { return len(snapshots(t, r)) == 0 })
}

func TestDatabasesAreCheckedAndRepaired(t *testing.T) {
	r := start(t, harness.Options{})
	r.Keys("3")
	r.See("Reads every database")
	r.Keys("c")
	r.Until("the end of the check", func() bool { return r.Shows("Every database is intact.") || r.Shows("damaged.") })
	r.See("Every database is intact.")
	r.Shot("databases")
}

func TestDamagedDatabaseIsRepaired(t *testing.T) {
	r := start(t, harness.Options{})
	r.Keys("2")
	r.See("No snapshots")
	r.Keys("n")
	r.See("Label")
	r.Keys("enter")
	r.See("The snapshot holds")
	// The file is replaced rather than written over, so the running server keeps the one it has open.
	file := filepath.Join(r.Dir, "bots", "bots.db")
	for _, beside := range []string{"-wal", "-shm"} {
		if err := os.Remove(file + beside); err != nil {
			t.Fatal(err)
		}
	}
	write(t, file+".new", strings.Repeat("This is no database. ", 500))
	if err := os.Rename(file+".new", file); err != nil {
		t.Fatal(err)
	}
	r.Keys("3")
	r.See("Reads every database")
	r.Keys("c")
	r.See("One database is damaged.")
	r.See("holds a good copy")
	r.Shot("databases-damaged")
	r.Keys("m")
	r.See("Repair the damaged databases?")
	r.Shot("databases-question")
	r.Keys("y")
	r.See("The damaged database is repaired.")
	r.Shot("databases-repaired")
	if head := read(file); !strings.HasPrefix(head, "SQLite format 3") {
		t.Fatalf("The file starts with %q after the repair.", head[:min(len(head), 30)])
	}
	r.Keys("c")
	r.See("Every database is intact.")
}

// claude writes the settings of Claude Code into the scratch home, and fails before anything is read when the server would look elsewhere.
func claude(t *testing.T, conn link.Conn) {
	t.Helper()
	home := os.Getenv("HOME")
	write(t, filepath.Join(home, ".claude", "CLAUDE.md"), "Always answer in short sentences.\n")
	write(t, filepath.Join(home, ".claude", "commands", "tidy.md"), "Tidy the folder and say what changed.\n")
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"permissions":{"allow":["Bash(ls:*)"]}}`)
	all, err := migratev1connect.NewMigrateServiceClient(conn).Sources(background(t), &migratev1.SourcesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range all.GetSources() {
		for _, p := range s.GetPlaces() {
			if !strings.HasPrefix(p.GetPath(), filepath.Dir(home)) {
				t.Fatalf("The server would import from %s, which is outside the test's folder.", p.GetPath())
			}
		}
	}
}

func TestImportIsPlannedShapedDoneAndUndone(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Prepare = func(_ string, conn link.Conn) { claude(t, conn) }
			r := start(t, o)
			r.Keys("4")
			r.See("Claude Code")
			r.Shot("import-" + name)
			client := migratev1connect.NewMigrateServiceClient(r.Conn)
			done := func() []*migratev1.Standing {
				all, err := client.Imports(background(t), &migratev1.ImportsRequest{})
				if err != nil {
					t.Fatal(err)
				}
				return all.GetImports()
			}
			if name == "small" {
				r.Keys("enter")
				r.See("What can come")
			}
			r.Keys("e")
			r.See("Filter What would come")
			r.Shot("plan-" + name)
			r.TabTo("listbox", "What would come")
			if name == "wide" {
				r.Keys("t")
				r.See("is left out")
				r.See("Import 2 items")
				r.Keys("t")
				r.See("Import 3 items")
			}
			if len(done()) != 0 {
				t.Fatal("Planning imported something.")
			}
			r.Keys("i")
			r.See("import can be undone")
			r.Shot("plan-question-" + name)
			r.Keys("y")
			r.Until("the import to end", func() bool { return r.Shows("items are done") || r.Shows("item is done") || r.Shows("failed") })
			r.See("What has no place in a profile")
			if r.Shows("Leave it out") {
				t.Fatalf("A finished import still offers to change it:\n%s", r.Text())
			}
			r.Shot("imported-" + name)
			all := done()
			if len(all) != 1 || all[0].GetLast().GetState() != "done" || all[0].GetLast().GetLanded() == 0 {
				t.Fatalf("The server's record is %v.\n%s", all, r.Text())
			}
			r.Keys("b")
			r.See("Imported")
			r.See("up to date")
			r.Shot("imports-" + name)
			r.TabTo("listbox", "Programs and imports")
			r.Keys("down")
			if name == "small" {
				r.Keys("enter")
			}
			r.See("Undo")
			r.Keys("u")
			r.See("Undo this import?")
			r.Keys("y")
			r.Until("the import to be undone", func() bool { all := done(); return len(all) == 1 && all[0].GetLast().GetState() == "undone" })
		})
	}
}

// TestImportIntoANewProfile chooses the parts of an import and where it goes, then brings what changed in the other program since.
func TestImportIntoANewProfile(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { claude(t, conn) }})
	r.Keys("4")
	r.See("Claude Code")
	r.Keys("e")
	r.See("Import 3 items")
	r.Keys("c")
	r.See("What to bring from Claude Code")
	r.Shot("plan-choices")
	r.TabTo("checkbox", "Keys, tokens and passwords")
	r.Keys("space")
	r.TabTo("textbox", "Into a new profile")
	r.Type("Not A Name!")
	r.TabTo("button", "Show what comes")
	r.Keys("enter")
	r.Until("the refusal of the name", func() bool {
		return r.Shows("What to bring from Claude Code") && r.Shows("✕") || r.Shows("name") && r.Shows("letters")
	})
	r.Shot("plan-refused")
	r.TabTo("textbox", "Into a new profile")
	for range "Not A Name!" {
		r.Keys("backspace")
	}
	r.Type("fresh")
	r.TabTo("button", "Show what comes")
	r.Keys("enter")
	r.Gone("What to bring from Claude Code")
	r.See("Import 3 items")
	r.Keys("i")
	r.See("new profile fresh")
	r.See("Keys and passwords come with it.")
	r.Shot("plan-new-profile")
	r.Keys("y")
	r.See("items are done")
	if _, err := os.Stat(filepath.Join(r.Dir, "profiles", "fresh")); err != nil {
		t.Fatal("The new profile is not there: ", err)
	}
}

func TestImportBringsWhatChanged(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { claude(t, conn) }})
	r.Keys("4")
	r.See("Claude Code")
	r.Keys("e")
	r.See("Import 3 items")
	r.Keys("i")
	r.See("import can be undone")
	r.Keys("y")
	r.See("items are done")
	r.Keys("b")
	r.See("up to date")
	write(t, filepath.Join(os.Getenv("HOME"), ".claude", "commands", "tidy.md"), "Tidy the folder, then list what changed.\n")
	r.Keys("r")
	r.See("one change since")
	r.Shot("import-changed")
	r.Keys("g")
	r.See("item is done")
	r.See("up to date")
	found := false
	err := filepath.WalkDir(filepath.Join(r.Dir, "profiles", "default"), func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.HasSuffix(path, ".md") {
			found = found || strings.Contains(read(path), "then list what changed")
		}
		return nil
	})
	if err != nil || !found {
		t.Fatalf("No file of the profile holds what changed: %v", err)
	}
}

func TestFolderIsPutAside(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		write(t, filepath.Join(os.Getenv("HOME"), ".openclaw", "openclaw.json"), "{}")
		claude(t, conn)
	}})
	folder := filepath.Join(os.Getenv("HOME"), ".openclaw")
	r.Keys("4")
	r.See("OpenClaw")
	r.Keys("/")
	r.Type("openclaw")
	r.Keys("enter")
	r.See("Put its folder aside")
	r.Keys("f")
	r.See("Put the folder of OpenClaw aside?")
	r.Shot("aside-question")
	r.Keys("enter")
	r.Gone("Put the folder of OpenClaw aside?")
	if _, err := os.Stat(folder); err != nil {
		t.Fatal("A stray Enter renamed the folder: ", err)
	}
	r.Keys("f")
	r.See("Put the folder of OpenClaw aside?")
	r.Keys("y")
	r.See("The folder is put aside.")
	if _, err := os.Stat(folder); err == nil {
		t.Fatal("The folder is still where it was.")
	}
	if _, err := os.Stat(folder + ".pre-migration"); err != nil {
		t.Fatal("The renamed folder is not there: ", err)
	}
}

func TestEveryControlByKeyboardAtTheSmallestSize(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.See("No backups")
	for _, control := range []string{"button Create a backup", "button Restore from a file here", "tab Archives"} {
		if stops := r.Reach(); !slices.Contains(stops, control) {
			t.Errorf("Tab never reaches the %s. It stops at: %s", control, strings.Join(stops, " > "))
		}
	}
	r.Keys("2")
	r.See("No snapshots")
	r.Shot("snapshots-small")
	r.Keys("3")
	r.See("Reads every database")
	r.Shot("databases-small")
	r.TabTo("button", "Check the databases")
}

func TestLight(t *testing.T) {
	r := start(t, harness.Options{Light: true, Prepare: func(_ string, conn link.Conn) { claude(t, conn) }})
	create(t, r)
	r.Shot("light-archives")
	r.Keys("4")
	r.See("Claude Code")
	r.Shot("light-import")
	r.Keys("e")
	r.See("Filter What would come")
	r.Shot("light-plan")
}
