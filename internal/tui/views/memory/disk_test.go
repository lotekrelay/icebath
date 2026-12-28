package memory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// checkboxes finds every checkbox.
var checkboxes = utility.Query{Role: "checkbox"}

// age makes every tracked path older by a number of days.
func age(t *testing.T, env *kit.Env, days int) {
	t.Helper()
	path := filepath.Join(home(t, env), "disk-cleanup", "tracked.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	for _, entry := range record["entries"].([]any) {
		entry.(map[string]any)["timestamp"] = time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	}
	if data, err = json.Marshal(record); err != nil {
		t.Fatal(err)
	}
	put(t, path, string(data))
}

func TestDiskCleanup(t *testing.T) {
	env := kittest.Start(t, Views()...)
	set(t, env, "disk_cleanup.enabled", "true")
	set(t, env, "disk_cleanup.every", "''") // Only the test runs a cleanup
	folder := filepath.Join(home(t, env), "scratch")
	for _, name := range []string{"one.tmp", "two.tmp", "three.tmp"} {
		put(t, filepath.Join(folder, name), "0123456789")
	}
	w := open(t, env, "disk-cleanup", "", wide)
	w.see("Nothing is tracked.")
	track := func(name string) {
		w.quiet()
		w.Press("a")
		w.see("Relative to")
		w.write("File or folder", filepath.Join(folder, name))
		if name == "one.tmp" {
			w.print("Tracking a path")
		}
		w.click("button", "Track")
		w.gone("Relative to")
		w.see(name)
	}
	track("one.tmp")
	track("two.tmp")
	track("three.tmp")
	w.quiet()
	w.print("The tracked files")

	w.Press("f")
	w.gone("one.tmp")
	w.quiet()
	w.click("row", "")
	w.see("Tracked since")
	w.print("A tracked file")
	w.Press("d")
	w.see("Delete ")
	w.Press("y")
	w.gone("Tracked since")
	w.quiet()

	age(t, env, 30)
	w.see("Deleted next time")
	w.Press("r")
	w.Press("u")
	w.see("Delete 1 due path")
	w.print("The question before a cleanup")
	w.Press("y")
	w.see("Nothing is tracked.")
	w.quiet()
	w.click("tab", "Summary")
	w.see("When you asked")
	w.print("The summary")
	left, err := os.ReadDir(folder)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Name() != "one.tmp" {
		t.Errorf("the folder has %v, want only the untracked file", left)
	}
}
