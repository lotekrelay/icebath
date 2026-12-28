// Package kittest mounts parts of the client in tests, on a server that runs inside the test and keeps its settings in a separate
// folder.
package kittest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Start starts a new server and returns an Env for a client connected to it. The server stops when the test ends.
func Start(t testing.TB, views ...kit.View) *kit.Env {
	t.Helper()
	apart(t)
	ctx, stop := context.WithCancel(context.Background())
	srv, err := icebath.Start(ctx, icebath.ServerOptions{Dir: folder(t), Private: true})
	if err != nil {
		stop()
		t.Fatal(err)
	}
	client, err := srv.Client(ctx, icebath.ClientOptions{
		Label: icebath.Label{Name: "icebath", Kind: icebath.KindTUI}, Answers: true,
		Features: []string{icebath.FeatureOpen, icebath.FeatureWidgets},
	})
	if err != nil {
		stop()
		_ = srv.Stop()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop()
		_ = client.Close()
		_ = srv.Stop()
	})
	return kit.NewEnv(ctx, client, folder(t), views)
}

// folder returns a new folder for a test. A test's folders share one parent, which only that test uses, the same way t.TempDir
// lays them out, and the parent is removed when the test ends. A server that has stopped can still be writing its last lines,
// so the removal is retried for a few seconds. If it still fails, the parent is left for the system to clean up with its other
// temporary files.
func folder(t testing.TB) string {
	t.Helper()
	made, _ := roots.LoadOrStore(t, &root{})
	r := made.(*root)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dir == "" {
		name := strings.Map(func(c rune) rune {
			if c == '/' || c == os.PathSeparator {
				return '-'
			}
			return c
		}, t.Name())
		dir, err := os.MkdirTemp("", name+"-")
		if err != nil {
			t.Fatal(err)
		}
		r.dir = dir
		t.Cleanup(func() {
			roots.Delete(t)
			for range 60 {
				if os.RemoveAll(dir) == nil {
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
	r.count++
	dir := filepath.Join(r.dir, fmt.Sprintf("%03d", r.count))
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// root is one test's parent folder.
type root struct {
	mu    sync.Mutex
	dir   string
	count int
}

// roots maps each running test to its root.
var roots sync.Map

// Mount shows node in a terminal with the given size, with everything a view needs around it.
func Mount(t testing.TB, env *kit.Env, node element.Node, size style.Size) *utility.Harness {
	t.Helper()
	if size.Empty() {
		size = style.Size{W: 120, H: 40}
	}
	return utility.Render(t, kit.Provide(env,
		component.Col(component.Props{Width: style.Full, Height: style.Full}, node),
	), &utility.Options{Terminal: utility.NewTerminal(size)})
}

// MountView shows a view by its ID, the same way the program does. The page that was opened last is on top, and Escape goes back.
func MountView(t testing.TB, env *kit.Env, id, arg string, size style.Size) *utility.Harness {
	t.Helper()
	if !env.Open(id, arg) {
		t.Fatalf("there is no view %q", id)
	}
	return Mount(t, env, pages(), size)
}

// pages shows the open pages with the last page on top, like the program.
var pages = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	open := kit.UsePages(c)
	component.UseCommands(c, component.Command{
		Item: component.Item{Label: "Back", Disabled: len(open) < 2}, Keys: []string{"esc"}, Run: func() { env.Back() },
	})
	shown := make([]element.Node, len(open))
	for i, p := range open {
		shown[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return component.Col(component.Props{Style: kit.Fill}, shown...)
})

// Settle waits until ok returns true, for content that a view loads in the background.
func Settle(t testing.TB, h *utility.Harness, ok func() bool) {
	t.Helper()
	h.WaitFor(ok, 20*time.Second)
}

// Shows reports whether a text is on the screen.
func Shows(h *utility.Harness, want string) bool {
	screen := h.Screen()
	for y := range screen.H {
		if containsText(screen.Row(y), want) {
			return true
		}
	}
	return false
}

func containsText(row, want string) bool {
	return len(want) > 0 && len(row) >= len(want) && indexOf(row, want) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// init removes the developer's private data from the test environment: every variable that contains a key, a token or a password,
// and the connection to their SSH agent. It runs before any test sets its own variables. The Go tools keep their caches, because a
// test that builds something would otherwise have to fill them again.
func init() {
	// A test that starts its own program again as a second process has already cleaned the environment, and has added the variables
	// that the process needs.
	if os.Getenv(cleaned) != "" {
		return
	}
	_ = os.Setenv(cleaned, "1")
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(name)
		for _, mark := range []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSPHRASE", "CREDENTIAL", "SSH_AUTH_SOCK"} {
			if strings.Contains(upper, mark) {
				_ = os.Unsetenv(name)
				break
			}
		}
	}
	quiet()
	if os.Getenv("GOCACHE") == "" {
		if cache, err := os.UserCacheDir(); err == nil {
			_ = os.Setenv("GOCACHE", filepath.Join(cache, "go-build"))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && os.Getenv("GOPATH") == "" {
		_ = os.Setenv("GOPATH", filepath.Join(home, "go"))
	}
}

// quiet stops every test from opening a link in the real browser on the user's computer. The client library opens a sign-in link
// with the first launcher it finds on PATH, so quiet puts a folder with launchers that do nothing at the front of PATH and removes
// the user's BROWSER variable. A test that wants to see the links puts its own launcher first on PATH.
func quiet() {
	dir := filepath.Join(os.TempDir(), "icebath-test-no-browser")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	names := []string{"xdg-open", "gio", "gvfs-open", "kde-open", "kde-open5", "exo-open", "x-www-browser", "wslview", "termux-open-url", "rundll32.exe"}
	if runtime.GOOS == "darwin" {
		names = append(names, "open")
	}
	for _, name := range names {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			continue
		}
		// Several test programs can get here at the same time, so each writes its own file and renames it into place.
		draft, err := os.CreateTemp(dir, name+"-")
		if err != nil {
			return
		}
		_, _ = draft.WriteString("#!/bin/sh\nexit 0\n")
		_ = draft.Chmod(0o755)
		_ = draft.Close()
		if os.Rename(draft.Name(), path) != nil {
			_ = os.Remove(draft.Name())
		}
	}
	_ = os.Unsetenv("BROWSER")
	_ = os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// cleaned is the variable that marks an environment that init has already cleaned.
const cleaned = "ICEBATH_TEST_ENVIRONMENT"

// apart gives a test its own empty home folder, so that the programs it starts cannot find the developer's sign-ins, settings or
// files. A test that has already set its own home folder keeps it.
func apart(t testing.TB) {
	t.Helper()
	if home := os.Getenv("HOME"); home != "" && strings.HasPrefix(home, os.TempDir()) {
		return
	}
	home := folder(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for name, folder := range map[string]string{
		"XDG_CONFIG_HOME": ".config", "XDG_DATA_HOME": ".local/share", "XDG_STATE_HOME": ".local/state", "XDG_CACHE_HOME": ".cache",
	} {
		t.Setenv(name, filepath.Join(home, folder))
	}
}
