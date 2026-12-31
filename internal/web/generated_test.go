package web

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestGenerated runs the generator into a scratch folder and compares: js/gen is what the server's protos give, byte for byte.
func TestGenerated(t *testing.T) {
	dir := t.TempDir()
	run := exec.Command("go", "run", "-tags", "goolm", "./internal/gen", dir)
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	fresh, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadDir("app/js/gen")
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh) != len(kept) {
		t.Errorf("js/gen has %d files, and the generator writes %d.", len(kept), len(fresh))
	}
	for _, entry := range fresh {
		want, _ := os.ReadFile(filepath.Join(dir, entry.Name()))
		got, _ := os.ReadFile(filepath.Join("app/js/gen", entry.Name()))
		if !bytes.Equal(want, got) {
			t.Errorf("js/gen/%s is not what the generator writes. Run go generate ./internal/web.", entry.Name())
		}
	}
}

// TestTypes checks every script against the generated declarations with the TypeScript compiler, where one is installed. The client is not
// built with it: it only finds a call that no longer fits the server.
func TestTypes(t *testing.T) {
	tsc, err := exec.LookPath("tsc")
	if err != nil {
		t.Skip("No tsc on this computer.")
	}
	if out, err := exec.Command(tsc, "-p", "jsconfig.json").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
