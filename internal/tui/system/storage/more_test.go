package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func TestPageOpensAtTheTabThatAnswers(t *testing.T) {
	for want, visits := range map[string][]shell.Visit{
		"store": {{}, {Target: "storage"}, {Target: "storage", Argument: "check"}}, "prune": {{Argument: "delete --idle 30"}, {Target: "autoprune"}},
		"save": {{Argument: "export"}, {Argument: "restore old.jsonl"}}, "import": {{Argument: "import claude"}},
		"files": {{Target: "disk-cleanup"}}, "prompt": {{Argument: "refresh"}, {Argument: "prompts apply"}},
	} {
		for _, v := range visits {
			if got := tab(v); got != want {
				t.Errorf("%+v opens %s, not %s.", v, got, want)
			}
		}
	}
}

func TestWhatAQuestionLeavesOut(t *testing.T) {
	for line, want := range map[string]string{
		"Dry run: would delete 3 ended sessions without messages. Run /storage empty apply to delete them.": "Would delete 3 ended sessions without messages.",
		"2 of 3 sessions can be repaired. Re-run without dry run to apply.":                                 "2 of 3 sessions can be repaired.",
		"Database size changed from 1 MB to 2 MB.":                                                          "Database size changed from 1 MB to 2 MB.",
	} {
		if got := withoutOrders(line); got != want {
			t.Errorf("%q became %q, not %q.", line, got, want)
		}
	}
	for path, want := range map[string][2]string{"~/a/b.txt": {"~/a", "b.txt"}, `C:\a\b.txt`: {`C:\a`, "b.txt"}, "/b": {"", "b"}, "b": {"", "b"}, "/a/folder/": {"/a", "folder/"}} {
		if folder, name := split(path); folder != want[0] || name != want[1] {
			t.Errorf("%q became %q and %q.", path, folder, name)
		}
	}
}

// TestUnusedChatsAreFoundAndDeleted looks for chats of a chat app that nobody wrote in, which the server finds by their age alone.
func TestUnusedChatsAreFoundAndDeleted(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		const idle = "20250601_090000_ababab"
		o.Prepare = func(dir string, conn link.Conn) {
			fill(t)(dir, conn)
			at := timestamppb.New(time.Now().Add(-30 * 24 * time.Hour))
			if _, err := store(conn).Import(background(t), &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{Session: &sessionsv1.Session{Id: idle, Source: "telegram", Created: at}}}}); err != nil {
				t.Fatal(err)
			}
			// Only the chat app itself gives a conversation its chat, so the test writes it into the store of its scratch server.
			stats, err := store(conn).Stats(background(t), &sessionsv1.StatsRequest{})
			if err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", stats.GetPath())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`UPDATE sessions SET session_key = 'agent:main:telegram:dm:42', chat_id = '42', chat_type = 'dm' WHERE id = ?`, idle); err != nil {
				t.Fatal(err)
			}
		}
		r := start(t, o)
		r.See("6 conversations")
		r.Keys("2")
		r.See("3 conversations would go")
		r.TabTo("combobox", "Look for")
		r.Keys("enter", "down", "enter")
		r.See("opened and never got a message")
		r.See("One conversation would go")
		r.Shot("prune-unused-" + name)
		r.TabTo("button", "Delete one")
		r.Keys("enter")
		r.See("Delete one conversation?")
		r.Keys("y")
		r.See("Deleted one conversation.")
		same(t, "after the deletion", held(t, r.Conn), ids(0, 1, 2, 3, 4))
	})
}

func TestBrokenPromptsAreFoundAndRepaired(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		const broken = "20250701_090000_cdcdcd"
		o.Prepare = func(_ string, conn link.Conn) {
			at := timestamppb.New(time.Now().Add(-time.Hour))
			if _, err := store(conn).Import(background(t), &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{Session: &sessionsv1.Session{Id: broken, Title: "Broken", Source: "tui", Created: at, Updated: at},
				SystemPrompt: "You help.", Tools: []string{"memory", "skill_view", "session_search"}, Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "Hello", Time: at}}}}}); err != nil {
				t.Fatal(err)
			}
		}
		r := start(t, o)
		count := func() int {
			got, err := store(r.Conn).RepairPrompts(background(t), &sessionsv1.RepairPromptsRequest{})
			if err != nil {
				t.Fatal(err)
			}
			return len(got.GetFindings())
		}
		if count() != 1 {
			t.Fatal("The server does not find the prompt this test breaks.")
		}
		r.Keys("6")
		r.See("Stored prompts")
		r.TabTo("button", "Check for broken ones")
		r.Keys("enter")
		r.See("One stored prompt is broken.")
		r.See(broken)
		r.Shot("prompt-broken-" + name)
		r.TabTo("button", "Repair one")
		r.Keys("enter")
		r.See("Repair one stored prompt?")
		r.Keys("n")
		r.Gone("Repair one stored prompt?")
		if count() != 1 {
			t.Fatal("It was repaired although the person said no.")
		}
		r.TabTo("button", "Repair one")
		r.Keys("enter")
		r.See("Repair one stored prompt?")
		r.Keys("y")
		r.See("One prompt was repaired.")
		if count() != 0 {
			t.Fatal("The prompt is still broken.")
		}
	})
}

func TestRefreshMarksEverySession(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = func(_ string, conn link.Conn) {
			at := timestamppb.New(time.Now().Add(-time.Hour))
			if _, err := store(conn).Import(background(t), &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{Session: &sessionsv1.Session{Title: "One", Source: "tui", Created: at, Updated: at},
				SystemPrompt: "You help.", Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "Hello", Time: at}}}}}); err != nil {
				t.Fatal(err)
			}
		}
		r := start(t, o)
		before, err := store(r.Conn).RefreshPrompts(background(t), &sessionsv1.RefreshPromptsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		r.Keys("6")
		r.See("Stored prompts")
		r.TabTo("button", "Refresh all")
		r.Keys("enter")
		r.See("Refresh the stored prompts?")
		r.Shot("prompt-refresh-" + name)
		r.Keys("y")
		r.See("One session builds its prompt")
		after, err := store(r.Conn).RefreshPrompts(background(t), &sessionsv1.RefreshPromptsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if after.GetEpoch() != before.GetEpoch()+2 {
			t.Fatalf("The window did not refresh the prompts: epoch %d after %d.", after.GetEpoch(), before.GetEpoch())
		}
	})
}

func TestSaveTakesAFilter(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = fill(t)
		r := start(t, o)
		r.See("5 conversations")
		r.Keys("3")
		r.See("Every conversation of this profile")
		r.TabTo("combobox", "Which")
		r.Keys("enter", "down", "enter")
		r.TabTo("button", "Conditions")
		r.Keys("enter")
		r.See("Which conversations")
		r.TabTo("textbox", "From")
		r.Type("telegram")
		r.See(`from "telegram"`)
		r.Shot("save-conditions-" + name)
		r.Keys("esc")
		r.Gone("Which conversations")
		r.TabTo("button", "See what it would save")
		r.Keys("enter")
		r.See("One conversation would be saved")
		r.See("14")
	})
}

func TestImportReadsInPages(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = func(_ string, conn link.Conn) {
			folder := foreigners(t, conn)["claude"]
			for i := range importPage + 5 {
				foreignFile(t, folder, fmt.Sprintf("44444444-4444-4444-8444-%012d", i), fmt.Sprintf("Question %d", i), 2)
			}
		}
		r := start(t, o)
		r.Keys("4")
		r.See(fmt.Sprintf("%d conversations so far", importPage))
		r.Shot("import-pages-" + name)
		r.TabTo("button", "Show more")
		r.Keys("enter")
		r.Gone("so far")
		r.TabTo("listbox", "Conversations to import")
		r.Keys("end")
		r.Until("the last page", func() bool { return r.Shows("Question") })
		if got := held(t, r.Conn); len(got) != 0 {
			t.Fatalf("Looking imported %v.", slices.Compact(got))
		}
	})
}

// TestSettingsAreTheLastTab goes from the page to the setting it speaks of and changes it there.
func TestSettingsAreTheLastTab(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		r := start(t, o)
		r.See("Settings")
		value := func() string {
			got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(background(t), &configv1.GetRequest{Key: autoKey})
			if err != nil {
				t.Fatal(err)
			}
			return got.GetSetting().GetValue()
		}
		r.Keys("2")
		r.See("Old conversations stay until")
		r.TabTo("button", "Automatic cleanup")
		r.Keys("enter")
		r.See("Automatic cleanup")
		r.Until("the setting", func() bool { return r.Shows("Delete old, unused sessions") })
		r.Shot("settings-" + name)
		if value() != "false" {
			t.Fatal("It is on before anybody turned it on.")
		}
		r.Until("the switch to have the focus", func() bool { return strings.HasPrefix(r.Focus(), "switch") })
		r.Keys("space")
		r.Until("the setting to turn on", func() bool { return value() == "true" })
		r.Keys("2")
		r.See("Automatic cleanup is on")
	})
}

// TestADamagedDatabaseIsNamedAsOne checks a file that is no database any more, which fails and leaves the store alone.
func TestADamagedDatabaseIsNamedAsOne(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = fill(t)
		r := start(t, o)
		r.See("5 conversations")
		stats, err := store(r.Conn).Stats(background(t), &sessionsv1.StatsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		damaged := filepath.Join(filepath.Dir(stats.GetPath()), "damaged.db")
		data, err := os.ReadFile(stats.GetPath())
		if err != nil {
			t.Fatal(err)
		}
		for i := 100; i < len(data); i++ {
			data[i] = 0xAA
		}
		if err := os.WriteFile(damaged, data, 0o600); err != nil {
			t.Fatal(err)
		}
		pick(r, "Repair the database")
		r.Keys("o")
		r.See("Copy the database first")
		r.Type(damaged)
		r.Shot("repair-form-" + name)
		r.TabTo("button", "Only check it")
		r.Keys("enter")
		r.See("failed")
		r.See("does not open cleanly")
		r.Shot("task-failed-" + name)
		same(t, "the store", held(t, r.Conn), ids(0, 1, 2, 3, 4))
		after, err := os.ReadFile(damaged)
		if err != nil || !slices.Equal(after, data) {
			t.Fatal("A check changed the file: ", err)
		}

		// The repair that follows is one of that file, and says that it failed.
		r.Keys("p")
		r.See("Repair the database?")
		r.Keys("y")
		r.See("Repair failed")
		r.Shot("task-repair-failed-" + name)
		same(t, "the store after the repair", held(t, r.Conn), ids(0, 1, 2, 3, 4))
	})
}
