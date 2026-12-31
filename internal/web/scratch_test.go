package web

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/icebath-server/v2/pkg/proc"
)

// homes are the variables that decide where a program keeps a person's files, with the folder each gets under the scratch folder. No test
// may touch the settings folder of the person at this computer: TestMain points all of them at a scratch folder before the first test runs
// and refuses to run when any still resolves outside it, and each server does the same again with a folder of its own.
var homes = map[string]string{
	"ICEBATH_HOME": "icebath", "HOME": "home", "USERPROFILE": "home", "XDG_CONFIG_HOME": "config", "XDG_DATA_HOME": "data",
	"XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "XDG_RUNTIME_DIR": "run", "APPDATA": "config", "LOCALAPPDATA": "data",
}

// offline are the variables that keep every program of a test on this computer. Requests for anything else go to a proxy nothing listens on,
// the go command fetches no module and no toolchain, and the program that opens a link takes it and opens nothing.
var offline = map[string]string{
	"HTTP_PROXY": closed, "HTTPS_PROXY": closed, "ALL_PROXY": closed, "NO_PROXY": loopback, "http_proxy": closed, "https_proxy": closed, "all_proxy": closed, "no_proxy": loopback,
	"BROWSER": "true", "GOPROXY": "off", "GOTOOLCHAIN": "local", "GOTELEMETRY": "off",
	// No sound system answers, so a server under test neither hears nor plays anything on this computer.
	"ALSA_CONFIG_PATH": os.DevNull, "PIPEWIRE_REMOTE": "none", "JACK_NO_START_SERVER": "1",
}

const closed, loopback = "http://127.0.0.1:9", "127.0.0.1,localhost,::1"

// inScratch are the variables that name something else inside the scratch folder: the buses of the service managers, where nothing listens,
// and the folder npm installs into, which would lie beside npm itself.
var inScratch = map[string]string{"DBUS_SESSION_BUS_ADDRESS": "unix:path=%s/run/no-bus", "DBUS_SYSTEM_BUS_ADDRESS": "unix:path=%s/run/no-bus", "NPM_CONFIG_PREFIX": "%s/npm", "npm_config_prefix": "%s/npm"}

// kept are the variables a test starts with, by their names in capitals. A server reads several hundred: keys and tokens, the folders of other
// programs, the desktop. No list of what to clear is ever complete, so everything outside this one goes. Every LC_ variable is kept too, and
// what this harness tells its own processes.
var kept = map[string]bool{
	"PATH": true, "LD_LIBRARY_PATH": true,
	"GOROOT": true, "GOMODCACHE": true, "GOCACHE": true, "GOTMPDIR": true, "GOFLAGS": true, "GOEXPERIMENT": true, "GOOS": true, "GOARCH": true, "CGO_ENABLED": true,
	"GOMAXPROCS": true, "GOMEMLIMIT": true, "GOGC": true, "GODEBUG": true, "GOTRACEBACK": true,
	"TMPDIR": true, "TEMP": true, "TMP": true, "LANG": true, "LANGUAGE": true, "TZ": true, "USER": true, "LOGNAME": true, "USERNAME": true, "SHELL": true,
	"SYSTEMROOT": true, "SYSTEMDRIVE": true, "WINDIR": true, "PATHEXT": true, "COMSPEC": true, "OS": true, "NUMBER_OF_PROCESSORS": true, "PROCESSOR_ARCHITECTURE": true,
	"PROGRAMFILES": true, "PROGRAMFILES(X86)": true, "PROGRAMW6432": true, "PROGRAMDATA": true, "COMMONPROGRAMFILES": true,
	"ICEBATH_TEST_SHOTS": true, "ICEBATH_TEST_CHROMIUM": true,
}

// keeps reports whether a test starts with the variable.
func keeps(name string) bool {
	name = strings.ToUpper(name)
	return kept[name] || strings.HasPrefix(name, "LC_") || strings.HasPrefix(name, "ICEBATH_WEB_TEST_")
}

// person holds the home folder and the session folder the run started with, which no variable of a test may name apart from those that say
// where programs and caches are.
var person struct{ home, session string }

// names reports whether a value holds a folder of the person.
func names(value string) bool {
	for _, folder := range []string{person.home, person.session} {
		if len(folder) > 1 && strings.Contains(value, folder) {
			return true
		}
	}
	return false
}

// servedBy names the variable that makes the test binary run as the server of a test, for the settings folder it holds. The server is a process
// of its own because it refuses the web client to every process it started itself, which the browser of a test would be.
const servedBy = "ICEBATH_WEB_TEST_SERVER"

// keptBy names the variable that makes the test binary run as the keeper of a test run, for the scratch folder it holds.
const keptBy = "ICEBATH_WEB_TEST_KEEPER"

// base is the scratch folder of the run. Everything temporary lies in it: homes, browser profiles, and what the go command and the TypeScript
// compiler leave.
var base string

func TestMain(m *testing.M) {
	if os.Getenv(keptBy) == "" && os.Getenv(servedBy) == "" {
		if code, over := rename(); over {
			os.Exit(code)
		}
	}
	if dir := os.Getenv(keptBy); dir != "" {
		os.Exit(keep(dir, os.Stdin))
	}
	if dir := os.Getenv(servedBy); dir != "" {
		os.Exit(serve(dir))
	}
	code, err := run(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "harness:", err)
		code = max(code, 2)
	}
	os.Exit(code)
}

// run runs the tests with a keeper beside them.
func run(m *testing.M) (code int, err error) {
	root, err := os.MkdirTemp("", "iw")
	if err != nil {
		return 0, err
	}
	if base, err = filepath.EvalSymlinks(root); err != nil {
		return 0, err
	}
	held, err := newKeeper(base)
	if err != nil {
		return 0, errors.Join(err, remove(base))
	}
	keeper = held
	defer func() { err = errors.Join(err, held.close()) }()
	if err := alone(base); err != nil {
		return 0, err
	}
	if err := isolate(base, os.Setenv); err != nil {
		return 0, err
	}
	code = m.Run()
	return code, closeBrowser()
}

// alone leaves this process nothing of the person but where programs are, and puts what programs write for a moment into the scratch folder.
// The go command goes on with the caches this binary was built from: under a scratch home it would fetch every module again. It runs before
// the homes move, since they decide where those caches are.
func alone(root string) error {
	vars := map[string]string{"TMPDIR": root, "TMP": root, "TEMP": root, "GOTMPDIR": root}
	if _, err := exec.LookPath("go"); err == nil {
		out, err := exec.Command("go", "env", "GOMODCACHE", "GOCACHE").Output()
		if err != nil {
			return fmt.Errorf("go env could not name the caches of the go command: %w", err)
		}
		caches := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(caches) != 2 || caches[0] == "" || caches[1] == "" {
			return fmt.Errorf("go env named no module cache and build cache: %q", out)
		}
		vars["GOMODCACHE"], vars["GOCACHE"] = caches[0], caches[1]
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	person.home, person.session = filepath.Clean(home), os.Getenv("XDG_RUNTIME_DIR")
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); name != "" && !keeps(name) {
			if err := os.Unsetenv(name); err != nil {
				return err
			}
		}
	}
	for name, value := range vars {
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	return nil
}

// isolate points every home at a folder under root, keeps every program on this computer, and checks where the homes resolve.
func isolate(root string, set func(name, value string) error) error {
	vars := maps.Clone(offline)
	for name, folder := range homes {
		vars[name] = filepath.Join(root, folder)
		if err := os.MkdirAll(vars[name], 0o700); err != nil {
			return err
		}
	}
	for name, value := range inScratch {
		vars[name] = strings.ReplaceAll(value, "%s", root)
	}
	for name, value := range vars {
		if err := set(name, value); err != nil {
			return err
		}
	}
	return within(root)
}

// within returns why this process could still reach files of the person, nil when every home lies under root.
func within(root string) error {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	settings, err := icebath.Home()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	for what, path := range map[string]string{"settings folder": settings, "home folder": home} {
		if inside, err := filepath.Rel(root, path); err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
			return fmt.Errorf("refusing to run: the %s resolves to %s, which is outside the test's folder %s", what, path, root)
		}
	}
	return nil
}

// scratch returns a folder of the test's own inside the folder of the run. Its name is short, since the path of a socket under it may not
// pass 108 bytes.
func scratch(t *testing.T) string {
	t.Helper()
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

// remove deletes a scratch folder. A program writes its last files a moment after it was told to stop, and a tool can leave files it made
// read-only, so the removal makes the folder writable and tries again until it is gone.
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

// keeper owns what must not outlive a test run: its processes and its scratch folder. It is a process of its own that hears the tests end
// by its standard input closing, so it cleans up as well after a test that failed, a panic, the time limit of go test and a kill.
type keeperProcess struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

var keeper *keeperProcess

func newKeeper(root string) (*keeperProcess, error) {
	k := &keeperProcess{cmd: exec.Command(os.Args[0])}
	k.cmd.Env = append(os.Environ(), keptBy+"="+root)
	var err error
	if k.in, err = k.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	out, err := k.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	k.out = bufio.NewReader(out)
	return k, k.cmd.Start()
}

// started hands a process this one started to the keeper.
func (k *keeperProcess) started(pid int) { fmt.Fprintf(k.in, "%d\n", pid) }

// close has the keeper clean up, and returns what it could not.
func (k *keeperProcess) close() error {
	_ = k.in.Close()
	said, _ := io.ReadAll(k.out)
	if err := k.cmd.Wait(); err != nil {
		return fmt.Errorf("the test run was not cleaned up: %s", strings.TrimSpace(string(said)))
	}
	return nil
}

// keep reads the IDs of processes until in ends, stops those that still run with everything they started, and removes the scratch folder.
func keep(root string, in io.Reader) int {
	// Ctrl+C reaches every process of the terminal, and this one has work to do then.
	signal.Ignore(os.Interrupt, syscall.SIGTERM)
	var pids []int
	for lines := bufio.NewScanner(in); lines.Scan(); {
		if pid, err := strconv.Atoi(lines.Text()); err == nil {
			pids = append(pids, pid)
		}
	}
	// A server ends by itself once the tests are gone. The browser does not.
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && !slices.ContainsFunc(pids, isBrowser) && slices.ContainsFunc(pids, runs); {
		time.Sleep(50 * time.Millisecond)
	}
	for _, pid := range pids {
		if runs(pid) {
			stopTree(pid)
		}
	}
	if err := remove(root); err != nil {
		fmt.Printf("The scratch folder %s could not be removed: %v\n", root, err)
		return 1
	}
	return 0
}

func runs(pid int) bool { return !proc.Gone(pid) && !proc.Zombie(pid) }

func isBrowser(pid int) bool {
	return runs(pid) && strings.Contains(proc.Command(pid), "--user-data-dir="+os.Getenv(keptBy))
}

// stopTree ends a process and everything it started, and waits until they are gone. What a browser starts goes on writing its profile for a
// moment after the browser itself is dead.
func stopTree(pid int) {
	all := append(proc.Descendants(pid), pid)
	for _, one := range all {
		if p, err := os.FindProcess(one); err == nil {
			_ = p.Kill()
		}
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && slices.ContainsFunc(all, runs); {
		time.Sleep(20 * time.Millisecond)
	}
}
