package harness_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/browser"

	"github.com/lotekrelay/icebath/v3/internal/tui2/internal/harness"
)

// desktop puts programs with the names of every browser and opener the SDK knows first on PATH, on a desktop with a screen, and returns the
// file each of them would write its name to.
func desktop(t *testing.T) string {
	bin := t.TempDir()
	ran := filepath.Join(bin, "ran")
	for _, name := range []string{"xdg-open", "gio", "gvfs-open", "kde-open", "kde-open5", "exo-open", "x-www-browser", "firefox", "google-chrome", "chromium",
		"chromium-browser", "brave-browser", "microsoft-edge", "open", "wslview", "rundll32.exe", "termux-open-url"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho "+name+" >> "+ran+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DISPLAY", ":0")
	return ran
}

// TestNoBrowserOpens opens links the way the server and the SDK do, on a desktop that has browsers. The harness records each link, and none
// of the desktop's programs starts, also when the recorder itself is gone.
func TestNoBrowserOpens(t *testing.T) {
	harness.Home(t)
	ran := desktop(t)
	if len(browser.Launchers()) < 3 {
		t.Fatal("The SDK found none of the desktop's browsers, so this test proves nothing.")
	}
	links := []string{"https://example.com/sign-in?a=1&b=two%20words", "http://127.0.0.1:7433/webapp/launch#ticket=abc&to=logs", "https://example.com/later"}
	open := func(n int) {
		t.Helper()
		if err := browser.Open(t.Context(), links[n-1]); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(20 * time.Second); !slices.Equal(harness.Opened(t), links[:n]); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("The record holds %q, not %q.", harness.Opened(t), links[:n])
			}
		}
	}
	open(1)
	open(2)
	// The program under the scratch folder is gone for the rest of the test. The next one in line takes the link and records it too.
	program, _, _ := strings.Cut(os.Getenv("BROWSER"), string(os.PathListSeparator))
	if err := os.Rename(program, program+".away"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Rename(program+".away", program); err != nil {
			t.Error(err)
		}
	})
	open(3)
	if started, err := os.ReadFile(ran); err == nil {
		t.Fatalf("A program of the desktop started: %s", started)
	}
}

// TestEachTestHasItsOwnRecord opens a link in one test and looks for it in the next.
func TestEachTestHasItsOwnRecord(t *testing.T) {
	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			harness.Home(t)
			if had := harness.Opened(t); len(had) != 0 {
				t.Fatalf("The record starts with %q.", had)
			}
			if err := browser.Open(t.Context(), "https://example.com/"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
