package keys_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
)

func TestServiceRebindPersistAndReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tui-keys.json")
	svc := keys.New(path)

	if got := svc.Hint(keys.CmdPalette); got != "Ctrl+K" {
		t.Fatalf("default palette hint = %q, want %q", got, "Ctrl+K")
	}
	if got := svc.CompactHint(keys.CmdPalette); got != "^K" {
		t.Fatalf("default compact palette hint = %q, want %q", got, "^K")
	}
	if got := svc.Hint(keys.CmdEmergencyStop); got != "Alt+." {
		t.Fatalf("default emergency stop hint = %q, want %q", got, "Alt+.")
	}
	if got := svc.Hint(keys.CmdShortcuts); got != "?" {
		t.Fatalf("default shortcuts hint = %q, want %q", got, "?")
	}

	// Rebind palette and verify reactive store + persistence across reload.
	if err := svc.Set(keys.CmdPalette, []string{"Ctrl+P"}); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if got := svc.Hint(keys.CmdPalette); got != "Ctrl+P" {
		t.Fatalf("rebound palette hint = %q, want %q", got, "Ctrl+P")
	}
	if !svc.IsCustom(keys.CmdPalette) {
		t.Fatalf("expected CmdPalette to be marked custom")
	}

	// Unbind a shortcut explicitly.
	if err := svc.Set(keys.CmdTheme, nil); err != nil {
		t.Fatalf("Set unbind failed: %v", err)
	}
	if got := svc.Hint(keys.CmdTheme); got != "" {
		t.Fatalf("unbound theme hint = %q, want empty", got)
	}

	// Reload from disk and verify both overrides survive.
	reloaded := keys.New(path)
	if !slices.Equal(reloaded.Keys(keys.CmdPalette), []string{"ctrl+p"}) {
		t.Fatalf("reloaded palette keys = %v, want [ctrl+p]", reloaded.Keys(keys.CmdPalette))
	}
	if len(reloaded.Keys(keys.CmdTheme)) != 0 {
		t.Fatalf("reloaded theme keys = %v, want unbound", reloaded.Keys(keys.CmdTheme))
	}

	// Reset single command and reset all.
	if err := reloaded.Reset(keys.CmdPalette); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if got := reloaded.Hint(keys.CmdPalette); got != "Ctrl+K" {
		t.Fatalf("after Reset palette hint = %q, want %q", got, "Ctrl+K")
	}
	if err := reloaded.ResetAll(); err != nil {
		t.Fatalf("ResetAll failed: %v", err)
	}
	if got := reloaded.Hint(keys.CmdTheme); got != "Alt+T" {
		t.Fatalf("after ResetAll theme hint = %q, want %q", got, "Alt+T")
	}
	if len(reloaded.Overrides()) != 0 {
		t.Fatalf("expected 0 overrides after ResetAll, got %v", reloaded.Overrides())
	}
}

func TestFormatHandlesLiteralPlusAndModifiers(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		compact string
	}{
		{"ctrl+k", "Ctrl+K", "^K"},
		{"ctrl+shift+z", "Ctrl+Shift+Z", "Ctrl+Shift+Z"},
		{"alt+.", "Alt+.", "Alt+."},
		{"+", "+", "+"},
		{"esc", "Esc", "Esc"},
		{"?", "?", "?"},
	}
	for _, tc := range cases {
		if got := keys.Format(tc.in); got != tc.want {
			t.Errorf("Format(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if got := keys.FormatCompact(tc.in); got != tc.compact {
			t.Errorf("FormatCompact(%q) = %q, want %q", tc.in, got, tc.compact)
		}
	}
}
