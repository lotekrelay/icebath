package harness_test

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// TestNothingSeesTheOtherProcesses holds that a test sees the processes of its own run and no others. A server asks who else has a file open
// before it replaces a damaged one, and refuses when it may not look into a process, which it may not for one outside. Nor does a page that
// lists what runs show what else the person runs.
func TestNothingSeesTheOtherProcesses(t *testing.T) {
	if name, err := os.Hostname(); err != nil || name != harness.Computer {
		t.Fatalf("The tests do not run under the other name (%q, %v), so they are not in a run of their own.", name, err)
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, entry := range entries {
		id, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		seen++
		// Every process a test can see is one it may look into.
		if _, err := os.ReadDir("/proc/" + entry.Name() + "/fd"); err != nil && !os.IsNotExist(err) && id != 1 {
			t.Errorf("Process %d is in the list, and the test may not look into it: %v", id, err)
		}
	}
	// The first process of the run, the tests, and whatever the tests started: never the hundreds of a person's computer.
	if seen < 2 || seen > 40 {
		t.Errorf("The test sees %d processes. It should see those of its own run alone.", seen)
	}
	if first, err := os.ReadFile("/proc/1/cmdline"); err != nil || !strings.Contains(string(first), ".test") {
		t.Errorf("The first process of the run should be the harness itself: %q, %v", strings.ReplaceAll(string(first), "\x00", " "), err)
	}
	if os.Getpid() == 1 {
		t.Error("The tests are the first process of their run. A program whose parent ends before it would stay behind unburied.")
	}
	// A program a test starts sees the same list.
	out, err := exec.Command("sh", "-c", "ls /proc | grep -c '^[0-9]'").Output()
	if n, _ := strconv.Atoi(strings.TrimSpace(string(out))); err != nil || n < 2 || n > 40 {
		t.Errorf("A program started by a test sees %q processes (%v).", strings.TrimSpace(string(out)), err)
	}
}

// TestAProgramLeftBehindIsBuried starts a program whose parent ends at once. The first process of the run takes leave of it, so it does
// not stay in the list as a process that ended and was never waited for.
func TestAProgramLeftBehindIsBuried(t *testing.T) {
	out, err := exec.Command("sh", "-c", "(sleep 0.2 >/dev/null 2>&1 & echo $!)").Output()
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(out))
	if _, err := strconv.Atoi(id); err != nil {
		t.Fatalf("The program left behind has no number: %q", id)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat("/proc/" + id); os.IsNotExist(err) {
			return
		}
		if time.Now().After(end) {
			state, _ := os.ReadFile("/proc/" + id + "/stat")
			t.Fatalf("Process %s ended and is still in the list after 10 seconds, so nobody took leave of it: %s", id, state)
		}
	}
}
