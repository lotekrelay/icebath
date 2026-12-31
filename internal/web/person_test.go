package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	links "github.com/lotekrelay/icebath-server/v2/pkg/browser"
)

// TestStartsWithNothingOfThePerson reads the environment the tests, their servers and the browser run in. It holds the variables in kept and
// the ones the harness sets, and nothing else, and apart from where programs and caches are found none of them names a folder of the person.
func TestStartsWithNothingOfThePerson(t *testing.T) {
	if person.home == "" {
		t.Fatal("The harness did not note the home folder the run started with.")
	}
	r := open(t, options{Path: "general"})
	check := func(whose string, all []string) {
		t.Helper()
		for _, entry := range all {
			name, value, _ := strings.Cut(entry, "=")
			_, home := homes[name]
			_, off := offline[name]
			_, in := inScratch[name]
			switch {
			case name == "" || keeps(name) || name == "PWD":
			case !home && !off && !in:
				t.Errorf("%s starts with %s, which is neither kept nor set by the harness.", whose, name)
			case names(value):
				t.Errorf("%s starts with %s, which names a folder of the person: %s", whose, name, value)
			}
		}
	}
	check("A test", os.Environ())
	check("A server", r.server.Env)
	check("The browser", r.b.cmd.Env)
	for _, name := range []string{"DISPLAY", "WAYLAND_DISPLAY", "CLAUDE_CONFIG_DIR", "ICEBATH_REAL_HOME", "ZDOTDIR", "SSH_AUTH_SOCK"} {
		if slices.ContainsFunc(append(os.Environ(), r.b.cmd.Env...), func(entry string) bool { return strings.HasPrefix(entry, name+"=") }) {
			t.Errorf("%s reaches a test.", name)
		}
	}
	if work, err := filepath.Rel(filepath.Dir(r.Dir), r.server.Dir); err != nil || strings.HasPrefix(work, "..") {
		t.Errorf("The server works in %s.", r.server.Dir)
	}
}

// TestServiceManagersAreOutOfReach asks the service managers for something, the way a server that installs its background service does.
func TestServiceManagersAreOutOfReach(t *testing.T) {
	for _, argv := range [][]string{{"systemctl", "--user", "show-environment"}, {"systemctl", "show-environment"}, {"loginctl", "list-sessions"}} {
		if _, err := exec.LookPath(argv[0]); err != nil {
			continue
		}
		if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err == nil {
			t.Errorf("%s reached a service manager:\n%s", strings.Join(argv, " "), out)
		}
	}
}

// TestALinkOpensNothing opens a link the way a server does. The program the harness names takes it, so no browser of this computer is tried.
func TestALinkOpensNothing(t *testing.T) {
	launchers := links.Launchers()
	if len(launchers) == 0 || !slices.Equal(launchers[0].Args, []string{"true", "%s"}) {
		t.Fatalf("The first program a link opens with is %v, not the one of the harness.", launchers)
	}
	if err := links.Open(t.Context(), "http://127.0.0.1:1/"); err != nil {
		t.Fatalf("The program of the harness did not take the link: %v", err)
	}
}
