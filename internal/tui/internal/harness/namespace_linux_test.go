package harness

import (
	"os"
	"testing"
)

// TestOnlyANamespaceOfItsOwnIsRenamed holds the harness to the namespace it makes. The half that renames the computer and the account runs
// where a variable says so, and a variable can be set by hand: in the system's own namespace that half would rename the real computer.
func TestOnlyANamespaceOfItsOwnIsRenamed(t *testing.T) {
	for _, c := range []struct {
		name, users string
		own         bool
	}{
		{"the system's own table", "         0          0 4294967295\n", false},
		{"one user as itself", "      1000       1000          1\n", true},
		{"the first user as itself", "0 0 1\n", true},
		{"one user as another", "0 1000 1\n", false},
		{"a range of users", "0 100000 65536\n", false},
		{"two lines", "0 1000 1\n1 100000 65535\n", false},
		{"a table that cannot be read", "", false},
	} {
		if got := ownNamespace(c.users); got != c.own {
			t.Errorf("%s: the harness may rename is %v, and it should be %v.", c.name, got, c.own)
		}
	}
	// Where the tests run under the other name, the table they see is of the kind the rule lets through.
	if name, err := os.Hostname(); err == nil && name == Computer {
		users, err := os.ReadFile("/proc/self/uid_map")
		if err != nil {
			t.Fatalf("The table of users cannot be read: %v", err)
		}
		if !ownNamespace(string(users)) {
			t.Errorf("The tests run under the other name with the table %q, which the rule would refuse.", users)
		}
	}
}
