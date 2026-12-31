package storage

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// finish waits for the task on the page to end well.
func finish(r *harness.Rig) {
	r.T.Helper()
	r.Until("the task to end", func() bool { return r.Shows("✓ done") || r.Shows("! done") || r.Shows("✕ failed") })
	if r.Shows("✕ failed") {
		r.T.Fatalf("The task failed:\n%s", r.Text())
	}
}

// TestRebuildLeavesTheFileAsItIs rebuilds the search index without compacting the database afterwards.
func TestRebuildLeavesTheFileAsItIs(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = func(dir string, conn link.Conn) {
			fill(t)(dir, conn)
			change(t, conn, `INSERT INTO messages_fts(messages_fts) VALUES ('delete-all')`)
		}
		r := start(t, o)
		r.See("5 conversations")
		pick(r, "Rebuild the search index")
		r.Keys("o")
		r.See("Compact the database afterwards")
		r.Shot("rebuild-form-" + name)
		r.TabTo("checkbox", "Compact the database afterwards")
		r.Keys("space")
		r.TabTo("button", "Rebuild")
		r.Keys("enter")
		finish(r)
		r.Shot("rebuild-kept-" + name)
		if indexed(t, r.Conn) == 0 {
			t.Fatal("The search index is still empty.")
		}
		if !r.Shows("was not compacted") {
			t.Fatalf("The page does not say that the database was left as it is:\n%s", r.Text())
		}
	})
}

// TestReconnectTakesAShorterGap looks for lost chats closer together than the two the store has, and then as far apart as they are.
func TestReconnectTakesAShorterGap(t *testing.T) {
	const donor, orphan, key = "20250901_090000_d00000", "20250901_091000_0f0000", "agent:main:telegram:dm:42"
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = func(_ string, conn link.Conn) {
			parted(t, conn, donor, orphan, key)
		}
		joined := func(r *harness.Rig) bool {
			return get(t, r.Conn, orphan).GetSession().GetPeer().GetSessionKey() == key
		}
		r := start(t, o)
		r.See("2 conversations")
		pick(r, "Reconnect lost chats")
		with := func(gap string) {
			r.Keys("o")
			r.See("Seconds between the two")
			r.TabTo("spinbutton", "Seconds between the two conversations")
			wipe(r)
			r.Type(gap)
			r.TabTo("button", "Reconnect")
		}
		with("60")
		r.Shot("reconnect-form-" + name)
		r.Keys("enter")
		r.Until("the task to find nothing", func() bool { return r.Shows("within 60s") || r.Shows("Reconnect lost chats?") })
		r.Shot("reconnect-none-" + name)
		if r.Shows("Reconnect lost chats?") || joined(r) {
			t.Fatalf("Two conversations five minutes apart were matched within one minute:\n%s", r.Text())
		}
		with("600")
		r.Keys("enter")
		r.See("Reconnect lost chats?")
		r.Keys("y")
		r.Until("the chat to be back", func() bool { return joined(r) })
		finish(r)
	})
}

// TestMarkersGoWithoutACopy clears markers without a copy of the database, which the question says, and with one.
func TestMarkersGoWithoutACopy(t *testing.T) {
	const marked = "20250904_090000_3a0000"
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = func(_ string, conn link.Conn) { marker(t, conn, marked) }
		r := start(t, o)
		r.See("One conversation")
		copies := func() int {
			all, _ := filepath.Glob(where(t, r.Conn) + ".*backup*")
			return len(all)
		}
		pick(r, "Clear bare tool markers")
		r.Keys("o")
		r.See("Copy the database first")
		r.Shot("markers-form-" + name)
		r.TabTo("checkbox", "Copy the database first")
		r.Keys("space")
		r.TabTo("button", "Clear them")
		r.Keys("enter")
		r.See("Clear bare tool markers?")
		r.See("No copy of the database")
		r.Shot("markers-bare-question-" + name)
		r.Keys("y")
		finish(r)
		if bare(t, r.Conn, marked) {
			t.Fatal("The marker is still there.")
		}
		if n := copies(); n != 0 {
			t.Fatalf("The database was copied %d times.", n)
		}
	})
}

// TestAStoreThatCannotBeRead keeps every task in reach while the server cannot read the store, and goes on by itself once it can.
func TestAStoreThatCannotBeRead(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		path := ""
		o.Prepare = func(dir string, conn link.Conn) {
			fill(t)(dir, conn)
			path = where(t, conn)
			alter(t, path, `ALTER TABLE sessions RENAME TO sessions_away`)
		}
		r := start(t, o)
		r.See("The store cannot be read")
		r.See("Rescue a damaged database")
		pick(r, "The store cannot be read")
		r.Shot("store-broken-" + name)
		back(r)
		r.Keys("/")
		wipe(r)
		r.Keys("enter")
		alter(t, path, `ALTER TABLE sessions_away RENAME TO sessions`)
		put(t, r.Conn, &sessionsv1.Transcript{Session: &sessionsv1.Session{Id: "20250905_090000_aaaacc", Title: "One more", Source: "tui", Created: ago(time.Hour), Updated: ago(time.Hour)},
			Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "Hello", Time: ago(time.Hour)}}})
		r.See("6 conversations")
	})
}

// TestAnExportIsChosenFromAFolder restores an export that the person picks from the files beside the one they named.
func TestAnExportIsChosenFromAFolder(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = fill(t)
		r := start(t, o)
		r.See("5 conversations")
		folder := t.TempDir()
		r.Keys("3")
		r.TabTo("textbox", "Folder on this computer")
		r.Type(folder)
		r.TabTo("button", "Save")
		r.Keys("enter")
		r.See("One file was saved on this computer.")
		if err := os.WriteFile(filepath.Join(folder, "notes.txt"), []byte("no export"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := store(r.Conn).Delete(background(t), &sessionsv1.DeleteRequest{Id: chats[0].id}); err != nil {
			t.Fatal(err)
		}
		r.TabTo("textbox", "File on this computer")
		wipe(r)
		r.Type(filepath.Join(folder, "which.jsonl"))
		r.TabTo("button", "Choose a file")
		r.Keys("enter")
		r.See("Choose an export")
		r.See("icebath_sessions.jsonl")
		r.Shot("restore-picker-" + name)
		// The other file is there and cannot be chosen, so the export is the one that has the highlight.
		r.Keys("enter")
		r.Gone("Choose an export")
		r.TabTo("button", "Restore")
		r.Keys("enter")
		r.Until("the conversation to be back", func() bool { return slices.Contains(held(t, r.Conn), chats[0].id) })
		r.See("already existed")
		if strings.Contains(r.Text(), "which.jsonl") {
			t.Fatalf("The field still names the first file:\n%s", r.Text())
		}
	})
}
