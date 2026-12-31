package web

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/proc"
)

// endsBy names the variable that has TestEnds end its test run the way it says.
const endsBy = "ICEBATH_WEB_TEST_ENDS"

// TestEnds is no test of its own: TestNothingIsLeft runs it in a process of its own, where it ends badly with a server and a browser open.
func TestEnds(t *testing.T) {
	how := os.Getenv(endsBy)
	if how == "" {
		t.Skip("TestNothingIsLeft runs this.")
	}
	open(t, options{Path: "general"})
	// A tool can leave files nobody may write.
	locked := filepath.Join(os.Getenv("HOME"), "go", "locked")
	if err := os.MkdirAll(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "file"), nil, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("open\n")
	switch how {
	case "fail":
		t.Fatal("It fails.")
	case "panic":
		panic("It panics.")
	case "kill":
		time.Sleep(time.Hour)
	}
}

// TestNothingIsLeft ends a test run in each way a run can end badly, and looks for its scratch and its processes.
func TestNothingIsLeft(t *testing.T) {
	for _, how := range []string{"fail", "panic", "kill"} {
		t.Run(how, func(t *testing.T) {
			// The name is short: the browser puts a socket below it, whose path may not pass 108 bytes.
			dir := filepath.Join(base, how[:1])
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestEnds$", "-test.v")
			cmd.Env = append(os.Environ(), endsBy+"="+how, "TMPDIR="+dir, "TMP="+dir, "TEMP="+dir, "ICEBATH_TEST_SHOTS=")
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			keeper.started(cmd.Process.Pid)
			var said strings.Builder
			one := make([]byte, 4096)
			for !strings.Contains(said.String(), "open\n") {
				n, err := out.Read(one)
				said.Write(one[:n])
				if err != nil {
					t.Fatalf("The run did not get to its end: %s", said.String())
				}
			}
			started := proc.Descendants(cmd.Process.Pid)
			if len(started) < 4 {
				t.Fatalf("The run has %d processes, so the browser and the server are not among them.", len(started))
			}
			if how == "kill" {
				_ = cmd.Process.Kill()
			}
			_, _ = io.Copy(io.Discard, out)
			if err := cmd.Wait(); err == nil {
				t.Fatal("The run passed.")
			}
			var left []os.DirEntry
			for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
				if left, err = os.ReadDir(dir); err == nil && len(left) == 0 {
					break
				}
			}
			for _, entry := range left {
				t.Errorf("%s was left behind.", entry.Name())
			}
			for _, pid := range started {
				if runs(pid) {
					t.Errorf("The process %d still runs: %s", pid, proc.Command(pid))
				}
			}
		})
	}
}
