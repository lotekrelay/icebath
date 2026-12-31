package harness_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/lotekrelay/icebath/v3/internal/tui2/internal/harness"
)

// TestNothingKnowsThisComputer asks for the name of this computer in a test and in a program a test starts.
func TestNothingKnowsThisComputer(t *testing.T) {
	if name, err := os.Hostname(); err != nil || name != harness.Computer {
		t.Fatal("The tests know the real name of this computer. On Linux that takes a system that allows user namespaces. Elsewhere there is no way yet.")
	}
	if runtime.GOOS != "linux" {
		return
	}
	if name, err := exec.Command("cat", "/proc/sys/kernel/hostname").Output(); err != nil || strings.TrimSpace(string(name)) != harness.Computer {
		t.Fatalf("A program a test starts knows the real name of this computer (%v).", err)
	}
}

// TestNothingKnowsThisAccount asks for the account in a test, and holds the user ID to the real one.
func TestNothingKnowsThisAccount(t *testing.T) {
	me, err := user.Current()
	if err != nil || me.Username != harness.Account || me.HomeDir != "/home/"+harness.Account && me.HomeDir != os.Getenv("HOME") {
		t.Fatal("The tests know the real name of this account. On Linux that takes a system that allows user namespaces. Elsewhere there is no way yet.")
	}
	file := filepath.Join(t.TempDir(), "mine")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if me.Uid != strconv.Itoa(os.Getuid()) {
		t.Error("The account has another user ID than its files.")
	}
}

// TestTheOtherNameGivesNoRights holds the process with the neutral name to what the person may do. It had the right to set that name, and a
// process that kept it would read and write what a test means to be out of reach.
func TestTheOtherNameGivesNoRights(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "closed")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "secret")
	if err := os.WriteFile(file, []byte("x"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(file); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("A file nobody may read was read: %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()
	if err := os.WriteFile(filepath.Join(dir, "new"), nil, 0o600); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("A file was made in a folder nobody may write: %v", err)
	}
	if status, err := os.ReadFile("/proc/self/status"); err == nil && !strings.Contains(string(status), "CapEff:\t0000000000000000") {
		t.Error("The tests run with rights the person does not have.")
	}
}
