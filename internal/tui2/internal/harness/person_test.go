package harness

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/browser"
)

// TestStartsWithNothingOfThePerson reads the environment a test runs in. It holds the variables in kept and the ones the harness sets, and
// nothing else, and apart from where programs and caches are found none of them names the home folder or the session folder the run
// started with.
func TestStartsWithNothingOfThePerson(t *testing.T) {
	if person.home == "" {
		t.Fatal("The harness did not note the home folder the run started with.")
	}
	Home(t)
	set := []string{"PWD", "BROWSER", takes} // The scratch folder the test works in, what takes its links, and where they are recorded.
	for name := range homes {
		set = append(set, name)
	}
	for name := range offline {
		set = append(set, name)
	}
	for name := range installs {
		set = append(set, name)
	}
	set = append(set, buses...)
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		switch {
		case keeps(name):
		case !slices.Contains(set, name):
			t.Errorf("A test starts with %s, which is neither kept nor set by the harness.", name)
		case names(value):
			t.Errorf("%s names a folder of the person: %s", name, value)
		}
	}
	for _, name := range cleared {
		if value, has := os.LookupEnv(name); has {
			t.Errorf("%s is set to %q in a test.", name, value)
		}
	}
	if home, err := os.UserHomeDir(); err != nil || names(home) {
		t.Errorf("The home folder of a test is %s (%v).", home, err)
	}
}

// TestServiceManagersAreOutOfReach asks the service manager of the session and the one of the system for something, the way a server that
// installs its background service does. Neither answers a test.
func TestServiceManagersAreOutOfReach(t *testing.T) {
	Home(t)
	for _, argv := range [][]string{{"systemctl", "--user", "show-environment"}, {"systemctl", "show-environment"}, {"loginctl", "list-sessions"}} {
		if _, err := exec.LookPath(argv[0]); err != nil {
			continue
		}
		if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err == nil {
			t.Errorf("%s reached a service manager:\n%s", strings.Join(argv, " "), out)
		}
	}
}

// TestALinkOpensNothing opens a link the way a server and a client do. The program the harness names takes it, so the launchers of this
// computer are never tried.
func TestALinkOpensNothing(t *testing.T) {
	Home(t)
	launchers := browser.Launchers()
	if len(launchers) == 0 || !strings.HasPrefix(launchers[0].Args[0], base) {
		t.Fatalf("The first program a link opens with is %v, not the one of the harness.", launchers)
	}
	if err := browser.Open(context.Background(), "http://127.0.0.1:1/"); err != nil {
		t.Fatalf("The program of the harness did not take the link: %v", err)
	}
	for end := time.Now().Add(patience); !slices.Equal(Opened(t), []string{"http://127.0.0.1:1/"}); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("The record holds %q.", Opened(t))
		}
	}
}

// TestACopyTakesTheLinkToo starts a copy of the test binary with a link, as the harness does on Windows and where a scratch folder lies on
// another disk than the binary, which a second name of the file cannot reach.
func TestACopyTakesTheLinkToo(t *testing.T) {
	Home(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), recorder)
	if err := duplicate(self, program); err != nil {
		t.Fatal(err)
	}
	const address = "https://example.com/copied"
	if out, err := exec.Command(program, address).CombinedOutput(); err != nil || !slices.Equal(Opened(t), []string{address}) {
		t.Fatalf("The record holds %q (%v): %s", Opened(t), err, out)
	}
}
