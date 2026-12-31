package programs_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"

	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/system/programs"
)

func TestMain(m *testing.M) { harness.Main(m) }

func start(t *testing.T, o harness.Options) *harness.Rig {
	t.Helper()
	o.Places = []shell.Place{{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{{ID: "programs", Title: "Programs", Areas: []string{"packages", "packages_downloads", "packages_path"}, View: programs.View}}}}
	r := harness.Start(t, o)
	r.Until("the list", func() bool {
		return r.Shows("Filter Programs") && r.Focus() == "listbox Programs"
	})
	return r
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// state reads a program back from the server.
func state(t *testing.T, conn link.Conn, name string) *packagesv1.Program {
	t.Helper()
	all, err := packagesv1connect.NewPackageServiceClient(conn).List(background(t), &packagesv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(all.GetPrograms(), func(p *packagesv1.Program) bool { return p.GetName() == name })
	if at < 0 {
		t.Fatalf("The server lists no %s.", name)
	}
	return all.GetPrograms()[at]
}

func runs(t *testing.T, conn link.Conn) []*packagesv1.Run {
	t.Helper()
	all, err := packagesv1connect.NewPackageServiceClient(conn).History(background(t), &packagesv1.HistoryRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return all.GetRuns()
}

// eventually is Rig.Until for what takes the server minutes, such as a failure after every retry of a download.
func eventually(r *harness.Rig, what string, ok func() bool) {
	r.T.Helper()
	for end := time.Now().Add(90 * time.Second); !ok() && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		r.Advance(50 * time.Millisecond)
	}
	r.Until(what, ok)
}

// empty clears the field that has the keyboard.
func empty(r *harness.Rig) {
	r.Keys("end")
	for range 12 {
		r.Keys("backspace")
	}
}

// pick filters the list to a program and leaves the focus on it.
func pick(r *harness.Rig, name string) {
	r.Keys("/")
	empty(r)
	r.Type(name)
	r.Keys("enter")
	r.Until("the program "+name, func() bool { return r.Shows(" match") && r.Focus() == "listbox Programs" })
}

// ask presses key until the question it leads to shows. A key that comes while the run before is still closing does nothing.
func ask(r *harness.Rig, key, question string) {
	r.T.Helper()
	r.Until("the question "+question, func() bool {
		if !r.Shows(question) {
			r.Keys(key)
		}
		return r.Shows(question)
	})
}

// modules is a Go module proxy on loopback with small programs in place of gopls, which the server builds with this computer's own Go. It
// is the one program that installs from start to end without the network.
type modules struct{ latest atomic.Value }

const gopls = "golang.org/x/tools/gopls"

func (m *modules) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rest, ok := strings.CutPrefix(r.URL.Path, "/"+gopls+"/@")
	if !ok {
		http.NotFound(w, r)
		return
	}
	info := func(version string) { fmt.Fprintf(w, `{"Version":%q,"Time":"2026-01-02T03:04:05Z"}`, version) }
	if rest == "latest" {
		info(m.latest.Load().(string))
		return
	}
	file := strings.TrimPrefix(rest, "v/")
	if file == "list" {
		_, _ = io.WriteString(w, "v0.24.0\nv0.25.0\nv0.26.0\n")
		return
	}
	version := strings.TrimSuffix(file, filepath.Ext(file))
	if !slices.Contains([]string{"v0.24.0", "v0.25.0", "v0.26.0"}, version) {
		http.NotFound(w, r)
		return
	}
	mod := "module " + gopls + "\n\ngo 1.21\n"
	switch filepath.Ext(file) {
	case ".info":
		info(version)
	case ".mod":
		_, _ = io.WriteString(w, mod)
	case ".zip":
		source := "package main\n\nfunc main() { println(\"gopls " + version + "\") }\n"
		if version == "v0.26.0" {
			source = "package main\n\nfunc main() { this does not compile }\n"
		}
		var data bytes.Buffer
		z := zip.NewWriter(&data)
		for name, text := range map[string]string{"go.mod": mod, "main.go": source} {
			f, _ := z.Create(gopls + "@" + version + "/" + name)
			_, _ = io.WriteString(f, text)
		}
		_ = z.Close()
		_, _ = w.Write(data.Bytes())
	default:
		http.NotFound(w, r)
	}
}

// proxied points Go at the module proxy, with a module cache of its own so nothing of it reaches the person's. It comes
// after the harness started, which names the caches of the build for every test.
func proxied(t *testing.T) *modules {
	t.Helper()
	m := &modules{}
	m.latest.Store("v0.25.0")
	web := httptest.NewServer(m)
	t.Cleanup(web.Close)
	for name, value := range map[string]string{"GOPROXY": web.URL, "GOMODCACHE": filepath.Join(t.TempDir(), "mod"), "GOFLAGS": "-modcacherw", "GOSUMDB": "off", "GONOSUMDB": "*", "GOTOOLCHAIN": "local"} {
		t.Setenv(name, value)
	}
	return m
}

// TestProgramFromStartToEnd installs, checks, updates, pins, resets and removes a program and reads each effect back from the server.
func TestProgramFromStartToEnd(t *testing.T) {
	r := start(t, harness.Options{})
	served := proxied(t)
	r.Shot("programs-wide")
	pick(r, "gopls")
	r.See("Download and install it")

	r.Keys("i")
	r.Until("the install", func() bool { all := runs(t, r.Conn); return len(all) == 1 && all[0].GetFinished() != nil })
	for _, step := range runs(t, r.Conn)[0].GetSteps() {
		if log, err := packagesv1connect.NewPackageServiceClient(r.Conn).Log(background(t), &packagesv1.LogRequest{Path: step.GetLog()}); err == nil {
			t.Fatal(log.GetText())
		}
	}
	r.See("Installed gopls 0.24.0.")
	got := state(t, r.Conn, "gopls")
	if got.GetState() != packagesv1.State_STATE_CURRENT || got.GetVersion() != "0.24.0" || !got.GetUsed() {
		t.Fatalf("The server does not have what the page installed: %v", got)
	}
	r.See("✓ gopls")
	r.See("A feature that keeps it running")
	r.Shot("programs-installed")
	r.Keys("w")
	r.See("What the run did")
	r.See("go install " + gopls + "@v0.24.0")
	r.Shot("programs-lines")
	r.Keys("esc")
	r.Gone("What the run did")
	r.Keys("h")
	r.Gone("Show everything")

	r.Keys("c")
	r.Until("the check", func() bool { return len(runs(t, r.Conn)) == 2 && runs(t, r.Conn)[0].GetOk() })

	// What was looked up shows on the program, and an update asks first in the server's words.
	r.Keys("n")
	r.See("gopls 0.25.0 is out.")
	r.See("Newer version")
	r.Shot("programs-newer")
	ask(r, "u", "Update gopls for every profile on this computer?")
	r.Shot("programs-question")
	r.Keys("enter") // The question starts on Cancel.
	r.Gone("for every profile on this computer?")
	if v := state(t, r.Conn, "gopls").GetVersion(); v != "0.24.0" {
		t.Fatalf("A stray Enter updated it to %s.", v)
	}
	ask(r, "u", "Update gopls for every profile on this computer?")
	r.Keys("y")
	r.Until("the update", func() bool { return state(t, r.Conn, "gopls").GetVersion() == "0.25.0" })
	r.Gone("is out")

	// A version that does not build fails with its log, and the version before stays.
	served.latest.Store("v0.26.0")
	r.Keys("p")
	r.See("Pin gopls")
	r.See("This icebath pins 0.24.0.")
	r.Until("the field", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
	r.Type("9.9.9")
	r.Shot("programs-pin")
	r.Keys("enter")
	r.See("has no version 9.9.9")
	r.Until("the form to take another version", func() bool { return strings.Count(r.Text(), "Could not pin gopls") == 2 }) // On the page and in the form.
	r.Shot("programs-pin-refused")
	empty(r)
	r.Type("0.26.0")
	r.Keys("enter")
	r.See("exit code 1")
	r.Keys("esc")
	r.Gone("Pin gopls")
	r.Until("the way to the log", func() bool { return r.Shows("Log L") })
	r.Shot("programs-failed")
	r.Keys("l")
	r.See("Log of the failure")
	r.See("unexpected name")
	r.Shot("programs-log")
	r.Keys("esc")
	r.Gone("Log of the failure")

	ask(r, "r", "Reset gopls to 0.24.0")
	r.Keys("y")
	r.Until("the reset", func() bool {
		p := state(t, r.Conn, "gopls")
		return p.GetPinned() == "0.24.0" && p.GetVersion() == "0.24.0"
	})
	r.Until("the end of the reset", func() bool { return r.Shows("Hide") })

	r.Keys("e")
	r.Until("its variables", func() bool { return r.Shows("Variables it needs") || r.Shows("needs no variables") })
	r.Keys("f")
	r.See("From icebath")
	r.Shot("programs-found")

	r.Keys("2")
	r.See("Filter Runs")
	r.See("Pin gopls")
	r.Shot("history-wide")
	r.Keys("down", "l")
	r.See("unexpected name")
	r.Keys("esc")
	r.Gone("Log of the failure")

	// The files are as installed until something changes one.
	r.Keys("3")
	r.See("Nothing verified yet")
	r.Shot("files-empty")
	r.Keys("v")
	r.See("1 program as installed.")
	r.Shot("files-wide")
	var binaries []string // One for each version, until a clean-up.
	_ = filepath.WalkDir(filepath.Join(r.Dir, "tools"), func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "gopls" && !d.IsDir() {
			binaries = append(binaries, path)
		}
		return nil
	})
	if len(binaries) == 0 {
		t.Fatal("The program store has no gopls.")
	}
	for _, binary := range binaries {
		if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.Keys("v")
	r.See("Changed since it was installed: gopls.")
	r.Shot("files-tampered")
	r.Until("the list of files", func() bool { return r.Focus() == "listbox Verified programs" })
	r.Keys("home", "c")
	r.Until("the repair", func() bool {
		return slices.ContainsFunc(binaries, func(binary string) bool {
			data, err := os.ReadFile(binary)
			return err == nil && len(data) > 1000
		})
	})
	r.Gone("Changed since it was installed: gopls.")
	r.See("1 program as installed.")
	ask(r, "u", "Delete what nothing uses?")
	r.Keys("y")
	r.Until("the clean-up", func() bool {
		return runs(t, r.Conn)[0].GetKind() == packagesv1.Kind_KIND_CLEAN && runs(t, r.Conn)[0].GetOk()
	})
	r.Until("the end of the clean-up", func() bool { return r.Shows("Hide") })

	r.Keys("1")
	pick(r, "gopls")
	ask(r, "g", "Install gopls again?")
	r.Keys("y")
	r.Until("the install", func() bool {
		return runs(t, r.Conn)[0].GetKind() == packagesv1.Kind_KIND_INSTALL && runs(t, r.Conn)[0].GetFinished() != nil
	})
	r.Until("the end of the install", func() bool { return r.Shows("Hide") })
	ask(r, "d", "Delete gopls from this computer?")
	r.Shot("programs-remove")
	r.Keys("y")
	r.Until("the removal", func() bool { return state(t, r.Conn, "gopls").GetState() == packagesv1.State_STATE_ABSENT })
	r.See("Removed gopls.")
}

// TestNoNetworkIsNotUpToDate drives what needs a download to the failure the server gives, because a test reaches nothing beyond loopback.
func TestNoNetworkIsNotUpToDate(t *testing.T) {
	r := start(t, harness.Options{})
	r.Keys("o")
	r.See("Asking where each program comes from")
	eventually(r, "the lookups to fail", func() bool { return r.Shows("No newer version could be looked up.") })
	if r.Shows("newest version.") {
		t.Fatalf("A failed lookup reads as up to date:\n%s", r.Text())
	}
	r.Shot("lookup-failed")
	pick(r, "ripgrep")
	r.Keys("i")
	eventually(r, "the failed install", func() bool { return len(runs(t, r.Conn)) == 1 && runs(t, r.Conn)[0].GetFinished() != nil })
	if runs(t, r.Conn)[0].GetOk() || state(t, r.Conn, "ripgrep").GetState() != packagesv1.State_STATE_ABSENT {
		t.Fatal("An install without a network worked.")
	}
	r.See("Hide")
	r.See("ripgrep")
	r.Shot("install-failed")
	r.Keys("2")
	r.See("✕ Install ripgrep")
	r.Shot("history-failed")
}

func TestEverythingAsksFirst(t *testing.T) {
	r := start(t, harness.Options{})
	ask(r, "shift+i", "Install what this profile needs?")
	r.See("ripgrep")
	r.Shot("install-missing")
	r.Keys("n")
	r.Gone("Install what this profile needs?")
	if len(runs(t, r.Conn)) != 0 {
		t.Fatal("It ran although the person said no.")
	}
	ask(r, "shift+i", "Install what this profile needs?")
	r.Keys("y")
	eventually(r, "the end of the run", func() bool { all := runs(t, r.Conn); return len(all) == 1 && all[0].GetFinished() != nil })
	r.See("Hide")
	r.Shot("install-missing-failed")
	r.Keys("shift+c")
	eventually(r, "the check", func() bool { all := runs(t, r.Conn); return len(all) == 2 && all[0].GetFinished() != nil })
	r.See("Show everything")
	r.Shot("check-failed")
}

func TestStop(t *testing.T) {
	held := make(chan struct{})
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-held:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(web.Close)
	t.Cleanup(func() { close(held) })
	r := start(t, harness.Options{})
	proxied(t)
	t.Setenv("GOPROXY", web.URL)
	pick(r, "gopls")
	r.Keys("i")
	r.See("Installing gopls")
	r.See("Stop")
	r.Shot("programs-running")
	r.Keys("2")
	r.See("It runs now")
	r.Keys("x")
	r.See("Stopped.")
	r.Until("the run to end on the server", func() bool { all := runs(t, r.Conn); return len(all) == 1 && !all[0].GetRunning() })
}

func TestSmallAndLight(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.Shot("programs-small")
	pick(r, "git")
	r.Keys("enter")
	r.See("from the system")
	r.Shot("programs-small-detail")
	r.Keys("esc")
	r.See("2 matches")
	stops := r.Reach()
	for _, want := range []string{"listbox Programs", "button Newer versions", "button Check all", "button Install missing"} {
		if !slices.Contains(stops, want) {
			t.Errorf("Tab never reaches the %s. It stops at: %s", want, strings.Join(stops, " > "))
		}
	}
	r.Keys("2")
	r.See("No runs yet")
	r.Shot("history-small")
	r.Until("the way to a first run to have the keyboard", func() bool { return r.Focus() == "button Check every program" })
	r.Keys("enter")
	eventually(r, "the first run to have the keyboard", func() bool { return r.Focus() == "listbox Runs" })
	r.See("Check every program")
	r.Keys("3")
	r.See("Nothing verified yet")
	r.Shot("files-small")
}

func TestLight(t *testing.T) {
	r := start(t, harness.Options{Light: true})
	r.Shot("programs-light")
	r.Keys("3")
	r.See("Nothing verified yet")
	r.Shot("files-light")
}

// TestSettings changes a switch in the page's last tab, which an action for the setting opens.
func TestSettings(t *testing.T) {
	for size, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(size, func(t *testing.T) {
			r := start(t, o)
			r.Until("the page to take keys", func() bool { return r.Focus() != "nothing" })
			value := func() string {
				got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(background(t), &configv1.GetRequest{Key: "packages.allow_lazy_installs"})
				if err != nil {
					t.Fatal(err)
				}
				return got.GetSetting().GetValue()
			}
			before := value()
			r.Keys("4")
			r.See("Download when needed")
			r.Shot("settings-" + size)
			r.Until("the settings to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
			r.Keys("/")
			r.Until("the filter to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "searchbox") })
			r.Type("packages.allow_lazy_installs")
			r.Until("the setting", func() bool {
				hosts := r.Find(utility.Query{Role: "option"})
				return len(hosts) > 0 && strings.HasPrefix(hosts[0].Label(), "Download when needed")
			})
			r.Keys("enter") // It opens the first match in its editor.
			r.Until("the switch to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "switch") })
			r.Keys("space")
			r.Until("the server to hold the change", func() bool { return value() != before && value() != "" })
		})
	}
}

// registry serves the versions of one Node package on loopback, and nothing of any other. The second one is too new to be let through.
func registry(t *testing.T) string {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bash-language-server" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"versions":{"5.8.1":{},"5.8.2":{},"5.9.0":{},"5.9.1":{}},"time":{"5.8.1":"2026-01-02T03:04:05Z","5.8.2":"2026-01-03T03:04:05Z","5.9.0":"2026-02-02T03:04:05Z","5.9.1":%q}}`,
			time.Now().UTC().Format(time.RFC3339))
	}))
	t.Cleanup(web.Close)
	return web.URL
}

// TestUpdateAll updates what the loopback sources serve and reads back what moved, what only got a newer pin and what stayed.
func TestUpdateAll(t *testing.T) {
	r := start(t, harness.Options{})
	proxied(t)
	t.Setenv("npm_config_registry", registry(t))
	pick(r, "gopls")
	r.Keys("i")
	r.See("Installed gopls 0.24.0.")
	// Somebody pins a program that is not installed.
	stream, err := packagesv1connect.NewPackageServiceClient(r.Conn).Pin(background(t), &packagesv1.PinRequest{Name: "bash-language-server", Version: "5.8.2"})
	if err != nil {
		t.Fatal(err)
	}
	for {
		event, err := stream.Receive()
		if err != nil {
			t.Fatal(err)
		}
		if done := event.GetDone(); done != nil {
			if !done.GetOk() {
				t.Fatalf("The pin failed: %v", done)
			}
			break
		}
	}
	_ = stream.Close()
	before := map[string]string{}
	all, err := packagesv1connect.NewPackageServiceClient(r.Conn).List(background(t), &packagesv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range all.GetPrograms() {
		before[p.GetName()] = p.GetPinned()
	}

	r.Keys("o")
	eventually(r, "the newer versions", func() bool { return r.Shows("2 newer versions could be looked up") && r.Shows("5.9.1") })
	r.Shot("update-all-found")
	ask(r, "shift+u", "Update everything for every profile on this computer?")
	r.See("gopls goes from 0.24.0 to 0.25.0.")
	r.See("The pins somebody chose move too: bash-language-server.")
	r.Shot("update-all-question")
	r.Keys("enter") // It starts on Cancel.
	r.Gone("Update everything for every profile")
	if v := state(t, r.Conn, "gopls").GetVersion(); v != "0.24.0" {
		t.Fatalf("A stray Enter updated to %s.", v)
	}
	ask(r, "shift+u", "Update everything for every profile on this computer?")
	r.Keys("y")
	eventually(r, "the end of the update", func() bool {
		last := runs(t, r.Conn)[0]
		return last.GetKind() == packagesv1.Kind_KIND_UPDATE && last.GetFinished() != nil && r.Shows("Hide")
	})
	r.See("Done: bash-language-server 5.9.0, gopls 0.25.0.")
	r.See("programs failed, such as") // What has no source without a network.
	r.Shot("update-all-done")
	if p := state(t, r.Conn, "gopls"); p.GetVersion() != "0.25.0" || p.GetPinned() != "0.25.0" {
		t.Errorf("gopls was not updated: %v", p)
	}
	if p := state(t, r.Conn, "bash-language-server"); p.GetPinned() != "5.9.0" || p.GetState() != packagesv1.State_STATE_ABSENT {
		t.Errorf("The program that is not installed should get a newer pin alone: %v", p)
	}
	all, err = packagesv1connect.NewPackageServiceClient(r.Conn).List(background(t), &packagesv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range all.GetPrograms() {
		if p.GetName() != "gopls" && p.GetName() != "bash-language-server" && p.GetPinned() != before[p.GetName()] {
			t.Errorf("%s moved from %s to %s, although nothing newer could be looked up.", p.GetName(), before[p.GetName()], p.GetPinned())
		}
	}
}

// TestDamagedDownloadsAreDeleted damages one of two packages in the scratch cache of Python downloads.
func TestDamagedDownloadsAreDeleted(t *testing.T) {
	r := start(t, harness.Options{})
	cache := filepath.Join(r.Dir, "cache", "uv", "archive-v0")
	put := func(bucket, name, wheel string) string {
		folder := filepath.Join(cache, bucket, name+"-1.0.dist-info")
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		for file, text := range map[string]string{"WHEEL": wheel, "METADATA": "Name: " + name + "\nVersion: 1.0\n", "RECORD": name + "/__init__.py,,\n"} {
			if err := os.WriteFile(filepath.Join(folder, file), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return filepath.Join(cache, bucket)
	}
	whole, damaged := put("aaaa", "sound", "Wheel-Version: 1.0\n"), put("bbbb", "torn", "Wheel-Version: 1.0\n")
	r.Keys("3")
	r.See("Nothing verified yet")
	r.Keys("v")
	r.See("Missing: ")
	if r.Shows("Delete the damaged downloads") {
		t.Fatalf("A whole cache reads as damaged:\n%s", r.Text())
	}
	put("bbbb", "torn", "Wheel-Ver\x00\x00\x00")
	r.Keys("v")
	r.See("holds 1 damaged package: torn.")
	r.Shot("files-damaged")
	ask(r, "r", "Delete the damaged downloads?")
	r.See("which every profile shares")
	r.Shot("files-damaged-question")
	r.Keys("enter") // It starts on Cancel.
	r.Gone("Delete the damaged downloads?")
	if _, err := os.Stat(damaged); err != nil {
		t.Fatal("A stray Enter deleted the damaged download: ", err)
	}
	ask(r, "r", "Delete the damaged downloads?")
	r.Keys("y")
	r.See("Deleted 1 damaged package")
	r.Shot("files-damaged-deleted")
	if _, err := os.Stat(damaged); !os.IsNotExist(err) {
		t.Errorf("The damaged download is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(whole, "sound-1.0.dist-info", "WHEEL")); err != nil {
		t.Errorf("The whole download is gone: %v", err)
	}
	found, err := packagesv1connect.NewPackageServiceClient(r.Conn).Verify(background(t), &packagesv1.VerifyRequest{})
	if err != nil || len(found.GetCorrupt()) != 0 {
		t.Errorf("The server still finds damage: %v %v", found.GetCorrupt(), err)
	}
}

// TestVariablesHideSecrets installs a stand-in for Chromium, the program that needs a variable, from a mirror on loopback. The server then
// reads a variable with a secret from its record of the installation.
func TestVariablesHideSecrets(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("The stand-in is pinned for Linux on amd64 alone.")
	}
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	header := &zip.FileHeader{Name: "chrome-linux64/chrome", Method: zip.Deflate}
	header.SetMode(0o755)
	f, err := z.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(f, "#!/bin/sh\necho Chromium 1.2.3.4\n")
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data.Bytes()))
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+digest {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "chrome.zip", time.Unix(1, 0), bytes.NewReader(data.Bytes()))
	}))
	t.Cleanup(mirror.Close)
	r := start(t, harness.Options{Prepare: func(dir string, conn link.Conn) {
		pins := map[string]any{"schema": 1, "packages": map[string]any{"chromium": map[string]any{"version": "9999+1.2.3.4", "artifacts": map[string]any{"linux-x64": map[string]any{
			"url": "https://cdn.playwright.dev/builds/cft/1.2.3.4/linux64/chrome-linux64.zip", "sha256": digest}}}}}
		written(t, filepath.Join(dir, "packages", "lock.json"), pins)
		if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "packages_downloads.mirrors", Value: `["` + mirror.URL + `"]`, Consented: true}); err != nil {
			t.Fatal(err)
		}
	}})
	pick(r, "chromium")
	r.Keys("i")
	eventually(r, "the install from the mirror", func() bool { all := runs(t, r.Conn); return len(all) == 1 && all[0].GetFinished() != nil })
	if p := state(t, r.Conn, "chromium"); p.GetState() != packagesv1.State_STATE_CURRENT {
		t.Fatalf("The stand-in is not installed: %v %v", p, runs(t, r.Conn)[0])
	}
	r.See("Hide")

	const hidden = "hunter2-not-for-the-screen"
	path := filepath.Join(r.Dir, "tools", "facts.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var facts map[string]any
	if err := json.Unmarshal(raw, &facts); err != nil {
		t.Fatal(err)
	}
	env := facts["packages"].(map[string]any)["chromium"].(map[string]any)["env"].(map[string]any)
	env["DEMO_TOKEN"], env["DEMO_ADDRESS"], env["DEMO_KEYBOARD"] = hidden, "https://me:"+hidden+"@example.invalid/", "qwerty"
	written(t, path, facts)

	r.See("Variables E")
	r.Keys("e")
	r.See("PLAYWRIGHT_BROWSERS_PATH")
	r.See("DEMO_TOKEN")
	r.See("Hidden, because")
	r.See("qwerty")
	if r.Shows("hunter2") {
		t.Fatalf("A secret shows in clear:\n%s", r.Text())
	}
	r.Shot("programs-variables")
	r.Keys("y")
	r.See("on the clipboard")
	text, err := r.Terminal().ReadClipboard()
	if err != nil || !strings.Contains(text, "PLAYWRIGHT_BROWSERS_PATH="+filepath.Join(r.Dir, "tools")) || !strings.Contains(text, "DEMO_TOKEN="+hidden) {
		t.Fatalf("The clipboard does not hold the variables: %v", err)
	}
	if r.Shows("hunter2") {
		t.Fatal("Copying shows a secret.")
	}
}

func written(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
