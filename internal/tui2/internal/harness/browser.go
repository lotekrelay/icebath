package harness

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lotekrelay/icebath-server/v2/pkg/browser"
)

// takes names the variable that makes a test binary take a link in place of the person's browser: it adds the address it is started with to
// the file the variable names. Every process of a test has the variable, so it means nothing to one that is started without an address.
const takes = "ICEBATH_HARNESS_BROWSER"

// recorder is the name of the test binary under the scratch folder of the run, by which the SDK starts it.
const recorder = "browser"

// stand is what BROWSER is set to in every test. [Main] makes it.
var stand string

// taking returns the address this process was started with to take in place of a browser, and false when it is another process of a test.
func taking() (string, bool) {
	if os.Getenv(takes) == "" || len(os.Args) != 2 || !browser.Openable(os.Args[1]) {
		return "", false
	}
	return os.Args[1], true
}

// browserless puts this test binary under root and returns the value of BROWSER that has the SDK, in this process and in what it starts,
// open every address with it. The SDK tries the entries in turn, and the browsers of the desktop after the last one failed. So the binary
// itself is the second entry, which takes the links when the one under root is gone, and neither ever fails.
func browserless(root string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	program := filepath.Join(root, recorder)
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	// Windows deletes no other name of a program that runs, so the scratch folder gets a copy there.
	if runtime.GOOS == "windows" || os.Link(self, program) != nil {
		if err := duplicate(self, program); err != nil {
			return "", err
		}
	}
	return program + string(os.PathListSeparator) + self, nil
}

// duplicate copies a program.
func duplicate(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// browsers returns why this process could reach the person's browser, nil when the test binary takes every link.
func browsers() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	first := browser.Launchers()
	if len(first) < 2 || strings.TrimSuffix(filepath.Base(first[0].Args[0]), ".exe") != recorder || first[0].Background ||
		first[1].Args[0] != self || first[1].Background || os.Getenv(takes) == "" {
		return fmt.Errorf("refusing to run: BROWSER is %q, which could open the person's browser", os.Getenv("BROWSER"))
	}
	return nil
}

// Opened returns every address that the window, the server or a program the test started opened in a browser, oldest first. No browser opens
// in a test. The window's own addresses are there once its action is over, and one another process opens can come a moment later.
func Opened(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(os.Getenv(takes))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return slices.Collect(strings.FieldsSeq(string(data)))
}

// browse records an address. It is the browser of the window in a test, and what the test binary does with a link.
func browse(_ context.Context, address string) error {
	f, err := os.OpenFile(os.Getenv(takes), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, address)
	return errors.Join(err, f.Close())
}
