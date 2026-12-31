package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	diskcleanupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1/diskcleanupv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func start(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = []shell.Place{{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{{ID: "storage", Title: "Storage", Targets: []string{"autoprune", "disk-cleanup"}, Count: Count, Areas: []string{"disk_cleanup", "sessions"}, View: View}}}}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func store(conn link.Conn) sessionsv1connect.SessionServiceClient {
	return sessionsv1connect.NewSessionServiceClient(conn)
}

// chat is a stored conversation for a test.
type chat struct {
	id, title, source string
	days              int // Since it was last used.
	messages          int
	pinned            bool
}

var chats = []chat{
	{id: "20250101_090000_aaaaaa", title: "Rename the build targets", source: "tui", days: 200, messages: 6},
	{id: "20250102_090000_bbbbbb", title: "Why the nightly export stalls", source: "telegram", days: 150, messages: 14},
	{id: "20250103_090000_cccccc", title: "Draft the release notes", source: "tui", days: 120, messages: 4},
	{id: "20250104_090000_dddddd", title: "Keep this one", source: "tui", days: 300, messages: 2, pinned: true},
	{id: "20251201_090000_eeeeee", title: "Plan the week", source: "desktop", days: 1, messages: 8},
}

// fill stores the chats on the server.
func fill(t *testing.T) func(string, link.Conn) {
	return func(_ string, conn link.Conn) {
		t.Helper()
		var all []*sessionsv1.Transcript
		for _, c := range chats {
			at := time.Now().Add(-time.Duration(c.days) * 24 * time.Hour)
			s := &sessionsv1.Session{Id: c.id, Title: c.title, Source: c.source, Created: timestamppb.New(at.Add(-time.Hour)), Updated: timestamppb.New(at), Ended: timestamppb.New(at),
				EndReason: "new_session", Model: "model-a", Pinned: c.pinned}
			var messages []*sessionsv1.Message
			for i := range c.messages {
				role := sessionsv1.Role_ROLE_USER
				if i%2 == 1 {
					role = sessionsv1.Role_ROLE_ASSISTANT
				}
				messages = append(messages, &sessionsv1.Message{Role: role, Text: fmt.Sprintf("Message %d of %s. ", i+1, c.title) + strings.Repeat("words ", 60), Time: timestamppb.New(at.Add(time.Duration(i-60) * time.Minute))})
			}
			all = append(all, &sessionsv1.Transcript{Session: s, Messages: messages})
		}
		done, err := store(conn).Import(background(t), &sessionsv1.ImportRequest{Transcripts: all})
		if err != nil {
			t.Fatal(err)
		}
		if len(done.GetIds()) != len(chats) {
			t.Fatalf("The server took %d of %d conversations.", len(done.GetIds()), len(chats))
		}
		for _, c := range chats {
			if c.pinned {
				if _, err := store(conn).Mark(background(t), &sessionsv1.MarkRequest{Id: c.id, Pinned: new(true)}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

// held returns the IDs of the conversations the server has.
func held(t *testing.T, conn link.Conn) []string {
	t.Helper()
	listed, err := store(conn).List(background(t), &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{IncludeArchived: true, IncludeHidden: true, IncludeEmpty: true}})
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, s := range listed.GetSessions() {
		all = append(all, s.GetId())
	}
	slices.Sort(all)
	return all
}

func ids(at ...int) []string {
	var all []string
	for _, i := range at {
		all = append(all, chats[i].id)
	}
	return all
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}

// wipe empties the field that has the keyboard.
func wipe(r *harness.Rig) { r.Keys("end", "ctrl+u") }

// pick filters the list to one row and opens it.
func pick(r *harness.Rig, words string) {
	r.Keys("/")
	wipe(r)
	r.Type(words)
	r.Keys("enter")
	r.Until("the row "+words, func() bool { return r.Shows(words) })
	if narrow(r) {
		r.Keys("enter")
	}
}

// narrow reports whether an item opens as a page of its own.
func narrow(r *harness.Rig) bool { return r.Screen().W < 96 }

// back goes from an open item to the list, where the window has room for one of them.
func back(r *harness.Rig) {
	if narrow(r) {
		r.Keys("esc")
		r.Until("the list to have the focus", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
	}
}

func looks(t *testing.T, each func(t *testing.T, name string, o harness.Options)) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) { each(t, name, o) })
	}
}

func TestStoreSaysWhatItHoldsAndCosts(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = fill(t)
		r := start(t, o)
		r.See("5 conversations, 34 messages")
		r.See("in order")
		if at := r.Focus(); at != "listbox Store and upkeep" {
			t.Fatalf("The list should have the focus, not %s.", at)
		}
		r.Shot("store-" + name)
		if name == "small" {
			r.Keys("enter")
		}
		r.See("telegram")
		r.Shot("store-sources-" + name)
	})
}

func TestCompactRunsToItsEnd(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = fill(t)
		r := start(t, o)
		r.See("5 conversations")
		pick(r, "Compact the database")
		r.Keys("u")
		r.See("Database size changed from")
		r.Until("the task to end", func() bool { return r.Shows("done") })
		r.Shot("task-compact-" + name)
		same(t, "after compacting", held(t, r.Conn), ids(0, 1, 2, 3, 4))
	})
}

func TestCheckChangesNothingAndRebuildIsNotNeeded(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = fill(t)
		r := start(t, o)
		r.See("5 conversations")
		pick(r, "Check the database")
		r.Keys("u")
		r.See("no repair")
		back(r)
		pick(r, "Rebuild the search index")
		r.Keys("l")
		r.See("The search index is healthy")
		r.Shot("task-unneeded-" + name)
	})
}

// TestCompactGoesOnAlthoughHeld has another process keep the database open, which the server refuses to work beside.
func TestCompactGoesOnAlthoughHeld(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = fill(t)
		r := start(t, o)
		r.See("5 conversations")
		stats, err := store(r.Conn).Stats(background(t), &sessionsv1.StatsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		file, err := os.Open(stats.GetPath())
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		other := exec.Command("sleep", "60")
		other.Stdin = file
		if err := other.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
		pick(r, "Compact the database")
		r.Keys("u")
		r.See("another process is using")
		r.See("Compact anyway")
		r.Shot("task-held-" + name)
		r.Keys("f")
		r.See("Compact the database anyway?")
		r.Shot("task-held-question-" + name)
		r.Keys("n")
		r.Gone("Compact the database anyway?")
		r.Keys("f")
		r.See("Compact the database anyway?")
		r.Keys("y")
		r.See("Database size changed from")
	})
}

func TestJournalModeAndRescueTakeTheirForms(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = fill(t)
		r := start(t, o)
		r.See("5 conversations")
		stats, err := store(r.Conn).Stats(background(t), &sessionsv1.StatsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		// The rescue reads a copy, since it refuses to vouch for a database that changes under it.
		// It lies beside the store, where the server knows which processes are its own.
		copied := filepath.Join(filepath.Dir(stats.GetPath()), "old.db")
		for _, beside := range []string{"", "-wal"} {
			data, err := os.ReadFile(stats.GetPath() + beside)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(copied+beside, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		pick(r, "Rescue a damaged database")
		r.Keys("o")
		r.See("Damaged database")
		r.Shot("rescue-form-" + name)
		wipe(r)
		r.Type(copied)
		r.TabTo("textbox", "New database")
		output := filepath.Join(t.TempDir(), "rescued.db")
		r.Type(output)
		r.Keys("enter")
		r.See("Recovered sessions to")
		r.Shot("rescue-done-" + name)
		if _, err := os.Stat(output); err != nil {
			t.Fatal(err)
		}
		back(r)
		pick(r, "Switch the journal mode")
		r.Keys("o")
		r.See("Write-ahead log (wal)")
		r.Shot("journal-form-" + name)
		r.Keys("down")
		r.TabTo("textbox", "Database file")
		r.Type(copied)
		r.TabTo("button", "Switch")
		r.Keys("enter")
		r.See("Switch the journal mode?")
		r.Keys("y")
		r.See("Switched journal mode for")
		header, err := os.ReadFile(copied)
		if err != nil || header[18] != 1 {
			t.Fatalf("The file still says journal mode %d: %v", header[18], err)
		}

		// The store itself goes back to what its setting says, and the server tells the person so.
		r.Keys("o")
		r.See("Database file")
		r.TabTo("textbox", "Database file")
		wipe(r)
		r.TabTo("button", "Switch")
		r.Keys("enter")
		r.See("Switch the journal mode?")
		r.Keys("y")
		r.Until("the switch to end", func() bool { return r.Shows("revert") || r.Shows("database is locked") })
		if !r.Shows("revert") { // The server itself was reading the store at that moment.
			r.Keys("o")
			r.See("Database file")
			r.TabTo("button", "Switch")
			r.Keys("enter")
			r.See("Switch the journal mode?")
			r.Keys("y")
		}
		r.See("revert")
		r.Shot("journal-done-" + name)
	})
}

func TestEmptyOnesAreCountedBeforeTheyGo(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		const empty = "20250105_090000_ffffff"
		o.Prepare = func(dir string, conn link.Conn) {
			fill(t)(dir, conn)
			at := timestamppb.New(time.Now().Add(-72 * time.Hour))
			if _, err := store(conn).Import(background(t), &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{Session: &sessionsv1.Session{Id: empty, Source: "tui", Created: at, Updated: at, Ended: at, EndReason: "new_session"}}}}); err != nil {
				t.Fatal(err)
			}
		}
		r := start(t, o)
		r.See("6 conversations")
		pick(r, "Delete empty conversations")
		r.Keys("l")
		r.See("1 ended session")
		if !slices.Contains(held(t, r.Conn), empty) {
			t.Fatal("Looking deleted it.")
		}
		r.Keys("u")
		r.See("Delete empty conversations?")
		r.Shot("empty-question-" + name)
		r.See("Would delete 1 ended session")
		if r.Shows("Run /storage") {
			t.Fatal("The question names a command.")
		}
		r.Keys("y")
		r.Until("the empty one to go", func() bool { return !slices.Contains(held(t, r.Conn), empty) })
		same(t, "after the tidying", held(t, r.Conn), ids(0, 1, 2, 3, 4))
	})
}

func TestPruneCountsFirstAndDeletesExactlyThat(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = fill(t)
		r := start(t, o)
		r.See("5 conversations")
		r.Keys("2")
		r.See("3 conversations would go")
		r.See("last used before")
		r.See("because it is pinned")
		r.Shot("prune-" + name)
		if name == "small" {
			r.Keys("c")
			r.See("Which conversations")
		}
		r.TabTo("textbox", "Title")
		r.Type("e")
		r.TabTo("textbox", "From")
		r.Type("tui")
		r.TabTo("textbox", "Messages")
		r.Type("lots")
		r.See("Enter a whole number")
		r.Shot("prune-problem-" + name)
		wipe(r)
		r.Gone("Enter a whole number")
		if name == "small" {
			r.Keys("esc")
		}
		r.See("2 conversations would go")
		same(t, "before the question", held(t, r.Conn), ids(0, 1, 2, 3, 4))
		r.TabTo("button", "Delete these 2")
		r.Keys("enter")
		r.See("Delete 2 conversations?")
		r.Shot("prune-question-" + name)
		r.Keys("n")
		r.Gone("Delete 2 conversations?")
		same(t, "after no", held(t, r.Conn), ids(0, 1, 2, 3, 4))
		r.Keys("enter")
		r.See("Delete 2 conversations?")
		r.Keys("y")
		r.See("Deleted 2 conversations.")
		r.Shot("prune-done-" + name)
		same(t, "after yes", held(t, r.Conn), ids(1, 3, 4))
	})
}

// TestPruneLeavesWhatWasNotCounted adds a conversation that fits while the question waits.
func TestPruneLeavesWhatWasNotCounted(t *testing.T) {
	r := start(t, harness.Options{Prepare: fill(t)})
	r.See("5 conversations")
	r.Keys("2")
	r.See("3 conversations would go")
	r.TabTo("button", "Delete these 3")
	r.Keys("enter")
	r.See("Delete 3 conversations?")
	at := timestamppb.New(time.Now().Add(-400 * 24 * time.Hour))
	const late = "20240101_090000_999999"
	if _, err := store(r.Conn).Import(background(t), &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{Session: &sessionsv1.Session{Id: late, Title: "Late", Source: "tui", Created: at, Updated: at, Ended: at},
		Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "Hello", Time: at}}}}}); err != nil {
		t.Fatal(err)
	}
	r.Keys("y")
	r.See("Deleted 3 conversations.")
	want := append([]string{late}, ids(3, 4)...)
	slices.Sort(want)
	same(t, "what is left", held(t, r.Conn), want)
}

func TestExportIsSavedAndRestored(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = fill(t)
		r := start(t, o)
		r.See("5 conversations")
		r.Keys("3")
		r.See("Every conversation of this profile")
		if at := r.Focus(); !strings.Contains(at, "Which") {
			t.Fatalf("The first field should have the focus, not %s.", at)
		}
		r.Shot("save-" + name)
		r.TabTo("button", "See what it would save")
		r.Keys("enter")
		r.See("5 conversations would be saved")
		r.Shot("save-look-" + name)
		folder := t.TempDir()
		r.TabTo("textbox", "Folder on this computer")
		r.Type(folder)
		r.TabTo("button", "Save")
		r.Keys("enter")
		r.See("One file was saved on this computer.")
		r.Shot("save-done-" + name)
		files, _ := filepath.Glob(filepath.Join(folder, "*.jsonl"))
		if len(files) != 1 {
			t.Fatalf("The folder holds %v.", files)
		}
		for _, c := range chats {
			if c.pinned {
				continue
			}
			if _, err := store(r.Conn).Delete(background(t), &sessionsv1.DeleteRequest{Id: c.id}); err != nil {
				t.Fatal(err)
			}
		}
		same(t, "after deleting", held(t, r.Conn), ids(3))
		r.TabTo("button", "Restore")
		r.Keys("enter")
		r.See("already existed")
		r.Shot("restore-done-" + name)
		same(t, "after restoring", held(t, r.Conn), ids(0, 1, 2, 3, 4))
		got, err := store(r.Conn).Get(background(t), &sessionsv1.GetRequest{Id: chats[1].id})
		if err != nil || len(got.GetMessages()) != chats[1].messages {
			t.Fatalf("The restored conversation holds %d messages: %v", len(got.GetMessages()), err)
		}
	})
}

func TestRestoreSaysWhatIsWrongWithAFile(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		r := start(t, o)
		r.Keys("3")
		r.TabTo("textbox", "File on this computer")
		r.Type("/no/such/file.jsonl")
		r.TabTo("button", "Restore")
		r.Keys("enter")
		r.See("cannot be read on this computer")
		bad := filepath.Join(t.TempDir(), "bad.jsonl")
		if err := os.WriteFile(bad, []byte("this is no export\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		r.TabTo("textbox", "File on this computer")
		wipe(r)
		r.Type(bad)
		r.TabTo("button", "Restore")
		r.Keys("enter")
		r.See("Restore aborted")
		r.Shot("restore-failed-" + name)
	})
}

// foreigners makes sure that the programs the server imports from keep their conversations in the scratch folder of the run, before any test lists
// one. A folder anywhere else would be the person's own.
func foreigners(t *testing.T, conn link.Conn) map[string]string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	// Every test and every other server of the run has its homes in a folder of its own below this one.
	home = filepath.Dir(filepath.Dir(home))
	if !strings.HasPrefix(filepath.Base(home), "icebath-test-") {
		t.Fatalf("%s is not the scratch folder of the run.", home)
	}
	all, err := store(conn).Importers(background(t), &sessionsv1.ImportersRequest{})
	if err != nil {
		t.Fatal(err)
	}
	folders := map[string]string{}
	for _, p := range all.GetImporters() {
		inside, err := filepath.Rel(home, p.GetFolder())
		if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
			t.Fatalf("%s is read from %s, which is outside the scratch folder %s.", p.GetTitle(), p.GetFolder(), home)
		}
		folders[p.GetName()] = p.GetFolder()
	}
	return folders
}

// foreignFile writes a conversation the way Claude Code keeps one.
func foreignFile(t *testing.T, folder, name, first string, turns int) string {
	t.Helper()
	var out strings.Builder
	for i := range turns {
		kind, text := "user", first
		if i > 0 {
			text = fmt.Sprintf("Turn %d about the parser.", i+1)
		}
		if i%2 == 1 {
			kind = "assistant"
		}
		line, _ := json.Marshal(map[string]any{"type": kind, "sessionId": name, "cwd": "/work/parser", "timestamp": time.Now().Add(-time.Duration(turns-i) * time.Minute).UTC().Format(time.RFC3339),
			"message": map[string]any{"role": kind, "content": text}})
		out.Write(append(line, '\n'))
	}
	at := filepath.Join(folder, "-work-parser", name+".jsonl")
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, []byte(out.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return at
}

func TestImportFromAnotherProgram(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = func(_ string, conn link.Conn) {
			folder := foreigners(t, conn)["claude"]
			foreignFile(t, folder, "11111111-1111-4111-8111-111111111111", "Make the parser faster", 60)
			foreignFile(t, folder, "22222222-2222-4222-8222-222222222222", "Explain the lexer", 4)
		}
		r := start(t, o)
		r.Keys("4")
		r.Until("the import tab", func() bool { return r.Shows("where the server runs") })
		r.See("Make the parser faster")
		r.Shot("import-" + name)
		r.TabTo("listbox", "Conversations to import")
		pick(r, "Make the parser faster")
		r.See("/work/parser")
		r.Shot("import-preview-" + name)
		if len(held(t, r.Conn)) != 0 {
			t.Fatal("Looking at it imported it.")
		}
		r.Keys("u")
		r.See("is in profile default")
		r.Shot("import-done-" + name)
		got := held(t, r.Conn)
		if len(got) != 1 {
			t.Fatalf("The server holds %v.", got)
		}
		stored, err := store(r.Conn).Get(background(t), &sessionsv1.GetRequest{Id: got[0]})
		if err != nil || stored.GetSession().GetSource() != "claude" || len(stored.GetMessages()) != 60 {
			t.Fatalf("The import holds %d messages from %s: %v", len(stored.GetMessages()), stored.GetSession().GetSource(), err)
		}
	})
}

func TestImportByPath(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		var at string
		o.Prepare = func(_ string, conn link.Conn) {
			foreigners(t, conn)
			at = foreignFile(t, t.TempDir(), "33333333-3333-4333-8333-333333333333", "Fix the flaky test", 2)
		}
		r := start(t, o)
		r.Keys("4")
		r.See("where the server runs")
		r.Keys("p")
		r.See("File on the server's computer")
		r.Type(at)
		r.Keys("enter")
		r.See("Choose the program:")
		r.Shot("import-path-unsure-" + name)
		r.TabTo("combobox", "Written by")
		r.Keys("enter")
		r.Type("Claude")
		r.Keys("enter")
		r.TabTo("button", "Import")
		r.Keys("enter")
		r.Until("the import", func() bool { return len(held(t, r.Conn)) == 1 })
	})
}

func files(conn link.Conn) diskcleanupv1connect.DiskCleanupServiceClient {
	return diskcleanupv1connect.NewDiskCleanupServiceClient(conn)
}

// tracked returns the files cleanup tracks, by path.
func tracked(t *testing.T, conn link.Conn) *diskcleanupv1.StatusResponse {
	t.Helper()
	now, err := files(conn).Status(background(t), &diskcleanupv1.StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return now
}

func TestCleanupListsAsksAndDeletes(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		var dueFile, kept, typed string
		o.Prepare = func(dir string, conn link.Conn) {
			folder := filepath.Join(dir, "scratch")
			if err := os.MkdirAll(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			dueFile, kept, typed = filepath.Join(folder, "test_parser.py"), filepath.Join(folder, "notes-research.md"), filepath.Join(folder, "table.csv")
			for path, kind := range map[string]string{dueFile: "test", kept: "research", typed: ""} {
				if err := os.WriteFile(path, []byte(strings.Repeat("x", 40000)), 0o600); err != nil {
					t.Fatal(err)
				}
				if kind == "" {
					continue
				}
				got, err := files(conn).Track(background(t), &diskcleanupv1.TrackRequest{Path: path, Category: kind})
				if err != nil || !got.GetTracked() {
					t.Fatalf("%s is not tracked: %s %v", path, got.GetSaid(), err)
				}
			}
			if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: switchKey, Value: "true", Consented: true}); err != nil {
				t.Fatal(err)
			}
		}
		r := start(t, o)
		r.Keys("5")
		now := tracked(t, r.Conn)
		if now.GetAutoCount() != 1 || len(now.GetItems()) != 2 {
			t.Fatalf("The server says: %s", now.GetSaid())
		}
		r.See("due in one file")
		r.See("tracked in 2 files")
		r.See(now.GetItems()[0].GetHeading())
		r.Shot("files-" + name)
		if name == "small" {
			r.Keys("enter")
		}
		r.Keys("u")
		r.See(strings.TrimSuffix(now.GetQuestion(), "?"))
		r.Shot("files-question-" + name)
		r.Keys("n")
		r.Gone(now.GetQuestion())
		if _, err := os.Stat(dueFile); err != nil {
			t.Fatal("It was deleted although the person said no.")
		}
		// The first run ends a moment after its question closed, and a second one starts only then.
		r.Until("the question again", func() bool {
			if !r.Shows(strings.TrimSuffix(now.GetQuestion(), "?")) {
				r.Keys("u")
			}
			return r.Shows(strings.TrimSuffix(now.GetQuestion(), "?"))
		})
		r.Keys("y")
		r.See("Deleted 1 path")
		r.Shot("files-done-" + name)
		if _, err := os.Stat(dueFile); !os.IsNotExist(err) {
			t.Fatal("The file that was due is still there: ", err)
		}
		if _, err := os.Stat(kept); err != nil {
			t.Fatal("A file that was not due went too: ", err)
		}

		// Track one by its path, stop tracking it, and turn cleanup off.
		r.Keys("a")
		r.See("File or folder on the server's computer")
		r.Type("/etc/hostname")
		r.Keys("enter")
		r.See("does not track")
		r.Shot("files-refused-" + name)
		wipe(r)
		r.Type(typed)
		r.Keys("enter")
		r.See("so give a")
		r.TabTo("combobox", "Kind")
		r.Keys("enter")
		r.Type("research")
		r.Keys("enter")
		r.Until("the kind to be chosen", func() bool { return r.Focus() == "combobox Kind" })
		r.TabTo("button", "Track it")
		r.Keys("enter")
		r.Until("the file to be tracked", func() bool { return len(tracked(t, r.Conn).GetItems()) == 2 })
		r.Gone("File or folder on the server's computer")
		r.Keys("o")
		r.Until("cleanup to be off", func() bool { return !tracked(t, r.Conn).GetEnabled() })
		back(r)
		pick(r, "table.csv")
		r.See("Stop tracking it")
		r.Keys("f")
		r.Until("the file to be forgotten", func() bool { return len(tracked(t, r.Conn).GetItems()) == 1 })
		if _, err := os.Stat(typed); err != nil {
			t.Fatal("Forgetting deleted it: ", err)
		}
	})
}

func TestOneFileIsDeletedAfterTheServersQuestion(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		var path string
		o.Prepare = func(dir string, conn link.Conn) {
			path = filepath.Join(dir, "scratch", "old-research.md")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("research"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		r := start(t, o)
		r.Keys("5")
		r.See("Nothing is due")
		if narrow(r) {
			r.Keys("enter")
		}
		r.See("Disk cleanup is off")
		back(r)
		r.See("Nothing is due")
		r.Shot("files-off-" + name)
		r.Keys("a")
		r.See("File or folder on the server's computer")
		r.Type(path)
		r.TabTo("combobox", "Kind")
		r.Keys("enter")
		r.Type("research")
		r.Keys("enter")
		r.Until("the kind to be chosen", func() bool { return r.Focus() == "combobox Kind" })
		r.TabTo("button", "Track it")
		r.Keys("enter")
		r.Gone("File or folder on the server's computer")
		r.See("old-research.md")
		r.Until("the list to have the focus", func() bool { return r.Focus() == "listbox Temporary files" })
		pick(r, "old-research.md")
		r.Keys("d")
		r.See("Delete old-research.md?")
		r.Keys("y")
		r.Until("the file to go", func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
		r.See("Deleted ")
	})
}

func TestPromptIsMeasuredRefreshedAndChecked(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		model := harness.NewModel(t)
		o.Prepare = func(_ string, conn link.Conn) { model.Connect(t, conn) }
		r := start(t, o)
		r.Keys("6")
		r.See("Descriptions of tools")
		r.See("model-a")
		if at := r.Focus(); !strings.Contains(at, "Started from") {
			t.Fatalf("The surface should have the focus, not %s.", at)
		}
		r.Shot("prompt-" + name)
		r.Keys("enter")
		r.Type("cron")
		r.Keys("esc")
		r.TabTo("button", "Check for broken ones")
		r.Keys("enter")
		r.See("No stored prompt is broken.")
		r.TabTo("button", "Refresh all")
		r.Keys("enter")
		r.See("Refresh the stored prompts?")
		r.Keys("y")
		r.See("No session keeps a prompt so far")
		r.Shot("prompt-stored-" + name)
	})
}
