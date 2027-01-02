package tui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestMain keeps every test away from the real home, settings, cache and keychain, opens no real browser,
// and stays off the public network unless ICEBATH_QA_NETWORK=1. Git started in a test folder never finds a
// repository above the temp folder, so a test cannot change the checkout it runs from.
func TestMain(m *testing.M) {
	root, err := os.MkdirTemp("", "icebath-tui-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for name, dir := range map[string]string{
		"HOME":            "home",
		"USERPROFILE":     "home",
		"APPDATA":         "config",
		"LOCALAPPDATA":    "cache",
		"ICEBATH_HOME":    "icebath",
		"XDG_CONFIG_HOME": "config",
		"XDG_DATA_HOME":   "data",
		"XDG_STATE_HOME":  "state",
		"XDG_CACHE_HOME":  "cache",
	} {
		path := filepath.Join(root, dir)
		if err := os.MkdirAll(path, 0o700); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Setenv(name, path)
	}
	ceiling := os.TempDir()
	if real, err := filepath.EvalSymlinks(ceiling); err == nil {
		ceiling = real
	}
	os.Setenv("GIT_CEILING_DIRECTORIES", ceiling)
	os.Setenv("BROWSER", "true")
	os.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	if os.Getenv("ICEBATH_QA_NETWORK") == "" {
		for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
			os.Setenv(name, "http://127.0.0.1:9")
		}
		os.Setenv("NO_PROXY", "127.0.0.1,localhost,::1")
		os.Setenv("no_proxy", "127.0.0.1,localhost,::1")
	}
	code := m.Run()
	os.RemoveAll(root)
	os.Exit(code)
}
