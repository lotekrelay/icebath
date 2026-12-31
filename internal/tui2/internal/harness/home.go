// Package harness starts an isolated icebath server with the terminal client on it for tests. Only _test.go files import it, so nothing
// in it reaches the program. It is a package rather than a set of _test.go files because Go does not let one package's tests use
// another's.
//
// # Isolation
//
// No test may touch the settings folder of the person at this computer. [Main] is the TestMain of every package that uses this one: it
// points every variable that names a home or a settings folder at a scratch folder before the first test runs, and ends the test run
// when any of them still resolves outside it. Each [Start] does the same again with a folder of its own. TestIsolation in internal/tui2
// fails for a test that starts or reaches a server any other way.
//
// The go command is the one program that keeps its caches where the build left them. A test that reads this repository's source runs it,
// and under a scratch home it would fetch every module from the network into that home. [Main] names its caches and turns its downloads
// off, and fails the run when a scratch folder cannot be removed.
//
// Everything else a server or a tool asks of the network goes to a proxy that is not there, and loopback works as it does outside a test.
//
// A home is not all a program knows of the person. API keys and tokens, the folders other programs keep their own settings in, the
// shell's own folder, the service managers of the session and of the system, the desktop with its clipboard and its browser profile and
// the sound devices are named by variables of their own, and no list of them is ever complete. So a test starts with the few variables
// in kept and nothing else: [Main] unsets every other variable of the process. Each test also gets buses that are not there and, in
// BROWSER, this test binary, which opens nothing and records each link it is given ([Opened]). So nothing under test reads an account of
// the person, writes a shell file, registers a service, opens a window or installs outside its scratch folder. A test that needs one of
// these variables sets it after the harness isolated it.
// A test works in a scratch folder, unless it chose one of its own, so an agent it starts never works on this repository.
package harness

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
)

// homes are the variables that decide where a program keeps a person's files, with the folder each gets under the scratch folder.
var homes = map[string]string{
	"ICEBATH_HOME": "icebath", "HOME": "home", "USERPROFILE": "home", "XDG_CONFIG_HOME": "config", "XDG_DATA_HOME": "data",
	"XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "XDG_RUNTIME_DIR": "run", "APPDATA": "config", "LOCALAPPDATA": "data",
}

// offline are the variables that keep requests on this computer. Go's own clients, npm, pip, git and curl follow the proxies. The
// go command fetches no module and no toolchain.
var offline = map[string]string{"HTTP_PROXY": nowhere, "HTTPS_PROXY": nowhere, "ALL_PROXY": nowhere, "NO_PROXY": loopback,
	"http_proxy": nowhere, "https_proxy": nowhere, "all_proxy": nowhere, "no_proxy": loopback,
	"GOPROXY": "off", "GOTOOLCHAIN": "local", "GOTELEMETRY": "off"}

const (
	nowhere  = "http://127.0.0.1:1"
	loopback = "localhost,127.0.0.1,::1"
)

// cleared are the variables of icebath that would point a client or a server at something of the person. [Main] unsets every variable
// outside kept, and these are unset again for each test, since a test before it may have set one.
var cleared = []string{"ICEBATH_PROFILE", "ICEBATH_SERVER_TOKEN", "ICEBATH_SERVER_PROFILE", "ICEBATH_DATA_DIR_SUFFIX", "ICEBATH_YOLO_MODE", "ICEBATH_REAL_HOME", "SUDO_USER"}

// kept are the variables a test starts with, by their names in capitals: where programs and their libraries are found, what the go
// command builds with and the caches [Main] names for it, where temporary files go, the language and the time zone, who runs the test
// and in which shell, what Windows needs to start a program, and where the pictures of a test are saved. Every LC_ variable is kept too.
var kept = map[string]bool{
	"PATH": true, "LD_LIBRARY_PATH": true,
	"GOROOT": true, "GOMODCACHE": true, "GOCACHE": true, "GOTMPDIR": true, "GOFLAGS": true, "GOEXPERIMENT": true, "GOOS": true, "GOARCH": true, "CGO_ENABLED": true,
	"GOMAXPROCS": true, "GOMEMLIMIT": true, "GOGC": true, "GODEBUG": true, "GOTRACEBACK": true,
	"TMPDIR": true, "TEMP": true, "TMP": true,
	"LANG": true, "LANGUAGE": true, "TZ": true,
	"USER": true, "LOGNAME": true, "USERNAME": true, "SHELL": true,
	"SYSTEMROOT": true, "SYSTEMDRIVE": true, "WINDIR": true, "PATHEXT": true, "COMSPEC": true, "OS": true, "NUMBER_OF_PROCESSORS": true, "PROCESSOR_ARCHITECTURE": true,
	"PROGRAMFILES": true, "PROGRAMFILES(X86)": true, "PROGRAMW6432": true, "PROGRAMDATA": true, "COMMONPROGRAMFILES": true,
	"ICEBATH_SHOTS": true,
}

// keeps reports whether a test starts with the variable.
func keeps(name string) bool {
	name = strings.ToUpper(name)
	return kept[name] || strings.HasPrefix(name, "LC_")
}

// buses are the variables that name the buses the service managers answer on: the session's for systemctl --user, and the system's for
// loginctl. A test gets an address nothing listens at for each.
var buses = []string{"DBUS_SESSION_BUS_ADDRESS", "DBUS_SYSTEM_BUS_ADDRESS"}

// installs are the variables of tools whose own default would be a folder beside the tool, which can lie in the person's home.
var installs = map[string]string{"NPM_CONFIG_PREFIX": "npm", "npm_config_prefix": "npm"}

// person holds the home folder and the session folder the run started with, which no variable of a test may name apart from the ones
// that say where programs and caches are.
var person struct{ home, session string }

// served names the variable that makes a test binary run as a server in a process of its own ([Other]), for the settings folder it holds.
// That folder is not the one the process started with, since a server in a test binary refuses to keep sessions there.
const served = "ICEBATH_HARNESS_SERVER"

// ran names the variable that makes a test binary run the package's program ([Program]), for the folder that holds its homes.
const ran = "ICEBATH_HARNESS_PROGRAM"

// Computer is what this computer is called for every test and for everything a test starts. The client shows that name in several places, and what
// a test shows, logs or draws says nothing of the person whose computer it is.
const Computer = "workshop"

// Account is what the account the tests run under is called for them and for everything they start.
const Account = "person"

// Main runs the tests of a package with every home in a scratch folder, in a process for which this computer is called
// [Computer]. Every package that uses the harness has
//
//	func TestMain(m *testing.M) { harness.Main(m) }
//
// program is what [Program] runs in a process of its own, for a package that tests one.
func Main(m *testing.M, program ...func() error) {
	if address, ok := taking(); ok {
		// A record that cannot be written is no failure, since the SDK would try the browsers of this computer next.
		if err := browse(context.Background(), address); err != nil {
			fmt.Fprintln(os.Stderr, "harness:", err)
		}
		os.Exit(0)
	}
	switch {
	case os.Getenv(served) != "":
		os.Exit(serve())
	case os.Getenv(ran) != "":
		os.Exit(run(program))
	}
	if code, over := rename(); over {
		os.Exit(code)
	}
	root, err := os.MkdirTemp("", "icebath-test-")
	if err == nil {
		err = tools()
	}
	if err == nil {
		err = sweep()
	}
	if err == nil {
		stand, err = browserless(root)
	}
	if err == nil {
		err = isolate(root, os.Setenv, os.Unsetenv)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "harness:", err)
		os.Exit(2)
	}
	if source, err = os.Getwd(); err != nil {
		fmt.Fprintln(os.Stderr, "harness:", err)
		os.Exit(2)
	}
	ready, base = true, root
	code := m.Run()
	if err := remove(root); err != nil {
		fmt.Fprintf(os.Stderr, "harness: The scratch folder %s could not be removed: %v\n", root, err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

// tools keeps the go command on the caches the build of this test binary used. It runs before the homes move, since the go command
// finds its caches through them. offline takes the network from it.
func tools() error {
	if _, err := exec.LookPath("go"); err != nil {
		return nil
	}
	out, err := exec.Command("go", "env", "GOMODCACHE", "GOCACHE").Output()
	if err != nil {
		return fmt.Errorf("go env could not name the caches of the go command: %w", err)
	}
	caches := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(caches) != 2 || caches[0] == "" || caches[1] == "" {
		return fmt.Errorf("go env named no module cache and build cache: %q", out)
	}
	for _, pair := range [][2]string{{"GOMODCACHE", caches[0]}, {"GOCACHE", caches[1]}} {
		if err := os.Setenv(pair[0], pair[1]); err != nil {
			return err
		}
	}
	return nil
}

// sweep notes the home folder and the session folder of the person and unsets every variable outside kept. It runs after tools, whose
// caches stay, and before the homes move.
func sweep() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	person.home, person.session = filepath.Clean(home), os.Getenv("XDG_RUNTIME_DIR")
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if name == "" || keeps(name) {
			continue
		}
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	return nil
}

// names reports whether value holds the home folder or the session folder of the person.
func names(value string) bool {
	for _, folder := range []string{person.home, person.session} {
		if len(folder) > 1 && strings.Contains(value, folder) {
			return true
		}
	}
	return false
}

// remove deletes a scratch folder. A server writes its last files a moment after it stopped, and a tool can leave files it made read-only,
// so the removal makes the folder writable and tries again until the folder holds still.
func remove(root string) error {
	var err error
	for range 200 {
		if err = os.RemoveAll(root); err == nil {
			return nil
		}
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walk error) error {
			if walk == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

// ready is set once Main isolated the process.
var ready bool

// base is the scratch folder of the test run. The folder of each test lies in it, so what a stopping server writes after its test ended
// goes when the run ends.
var base string

// source is the folder of the package under test, where its tests start.
var source string

// work names the folder under a scratch folder that a test, and a program it starts, works in.
const work = "work"

// isolate points every home at a folder under root, checks where they resolve, and keeps requests on this computer.
func isolate(root string, set func(name, value string) error, unset func(name string) error) error {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	for name, folder := range homes {
		dir := filepath.Join(root, folder)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := set(name, dir); err != nil {
			return err
		}
	}
	for name, value := range offline {
		if err := set(name, value); err != nil {
			return err
		}
	}
	for _, name := range buses {
		if err := set(name, "unix:path="+filepath.Join(root, "run", "no-bus")); err != nil {
			return err
		}
	}
	for name, folder := range installs {
		if err := set(name, filepath.Join(root, folder)); err != nil {
			return err
		}
	}
	for name, value := range map[string]string{"BROWSER": stand, takes: filepath.Join(root, "opened")} {
		if err := set(name, value); err != nil {
			return err
		}
	}
	for _, name := range cleared {
		if err := unset(name); err != nil {
			return err
		}
	}
	return isolated(root)
}

// isolated returns why the process could still reach files of the person, nil when every home lies under root.
func isolated(root string) error {
	settings, err := icebath.Home()
	if err != nil {
		return err
	}
	file, err := link.File()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	for what, path := range map[string]string{"settings folder": settings, "client's settings file": file, "home folder": home} {
		inside, err := filepath.Rel(root, path)
		if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
			return fmt.Errorf("refusing to run: the %s resolves to %s, which is outside the test's folder %s", what, path, root)
		}
	}
	return browsers()
}

// Home gives a test homes of its own and returns its settings folder. It fails the test when anything still resolves outside them.
func Home(t *testing.T) string {
	t.Helper()
	if !ready {
		t.Fatal("The package lacks func TestMain(m *testing.M) { harness.Main(m) }, so this test could touch the person's settings folder.")
	}
	root := scratch(t)
	err := isolate(root, func(name, value string) error { t.Setenv(name, value); return nil },
		func(name string) error { t.Setenv(name, ""); return os.Unsetenv(name) })
	if err != nil {
		t.Fatal(err)
	}
	if at, err := os.Getwd(); err == nil && at == source {
		folder := filepath.Join(root, work)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Chdir(folder)
	}
	dir, err := icebath.Home()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// scratch returns a folder of the test's own inside the folder of the run, removed when the test ends. A server writes its last files a
// moment after it stopped, so the removal waits for the folder to hold still, where testing.T.TempDir would fail the test on the first
// file it met. Its name is short, since the path of a socket under it may not pass 108 bytes.
func scratch(t *testing.T) string {
	t.Helper()
	if !ready {
		t.Fatal("The package lacks func TestMain(m *testing.M) { harness.Main(m) }, so this test could touch the person's settings folder.")
	}
	root, err := os.MkdirTemp(base, "t")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := remove(root); err != nil {
			t.Errorf("The scratch folder %s could not be removed: %v", root, err)
		}
	})
	return root
}

// run runs the package's program once every home of this process lies in the folder it was given.
func run(program []func() error) int {
	err := isolated(os.Getenv(ran))
	if err == nil {
		// A server in a test binary keeps no sessions in the settings folder the process started with.
		err = os.Setenv("ICEBATH_HOME", filepath.Join(os.Getenv(ran), "program"))
	}
	if err == nil {
		err = program[0]()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "harness:", err)
		return 1
	}
	return 0
}

// serve runs a server for [Other] in this process until its standard input closes.
func serve() int {
	dir := os.Getenv(served)
	if err := isolated(filepath.Dir(dir)); err != nil {
		fmt.Fprintln(os.Stderr, "harness:", err)
		return 2
	}
	s, err := icebath.Start(context.Background(), icebath.ServerOptions{Dir: dir, Dedicated: true, Listen: "127.0.0.1:0", Webapp: webapp})
	if err != nil {
		fmt.Fprintln(os.Stderr, "harness:", err)
		return 1
	}
	fmt.Println(s.Address())
	var one [1]byte
	_, _ = os.Stdin.Read(one[:])
	runtime.KeepAlive(s)
	if err := s.Stop(); err != nil {
		return 1
	}
	return 0
}
