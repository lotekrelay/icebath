package extensions

import (
	"slices"
	"testing"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
)

// TestGrown proves that what a version may do more is told apart from what it could do already.
func TestGrown(t *testing.T) {
	const program = "Runs as a native program on this computer with your permissions."
	for name, x := range map[string]struct {
		runtime, asks string
		had, may      []string
		more          []string
	}{
		"a new permission":              {"program", "program", nil, []string{program, "Connects to example.com."}, []string{"Connects to example.com."}},
		"one more in a list":            {"program", "program", []string{"Connects to a.com."}, []string{program, "Connects to a.com, b.com."}, []string{"Connects to a.com, b.com.", "New: b.com"}},
		"one less in a list":            {"program", "program", []string{"Connects to a.com, b.com."}, []string{program, "Connects to a.com."}, nil},
		"variables are not files":       {"", "", []string{"Reads KEY."}, []string{"Reads variables KEY."}, []string{"Reads variables KEY."}},
		"from the sandbox to a program": {"wasm", "program", nil, []string{program}, []string{program}},
		"asked no more": {"", "", []string{"Runs MCP servers a as local programs.", gated + "a that can change something."}, []string{"Runs MCP servers a as local programs."},
			[]string{"Calls MCP servers a without asking you before each call that can change something."}},
		"asked no more and gone": {"", "", []string{"Runs MCP servers a as local programs.", gated + "a that can change something."}, nil, nil},
	} {
		more, rest := grown(&extensionsv1.Extension{Runtime: x.runtime, Grants: x.had}, &extensionsv1.Review{Runtime: x.asks, Grants: x.may})
		var said []string
		for _, line := range more {
			said = append(said, line.Text)
		}
		if !slices.Equal(said, x.more) {
			t.Errorf("%s: %q is new, want %q. The rest: %v", name, said, x.more, rest)
		}
	}
}
