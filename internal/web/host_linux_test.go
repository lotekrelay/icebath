package web

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// renamedBy names the variable that tells the test binary which half of the renaming it is in.
const renamedBy = "ICEBATH_WEB_TEST_RENAMED"

// rename runs the tests once more in a process for which this computer is called neutral and the account person, and which sees no process but its
// own, and returns how that process ended. The server, the terminal's client and the browser are its children, so none of them can read the real names
// or see what else runs on this computer. The user ID stays the same, and with it what belongs to whom. In that process it returns false, and real
// holds the real names. Where the system allows no such process it returns false as well, and nothing is renamed.
//
// It takes three processes. This one stays outside and waits. The first one inside names the computer and the account, mounts the list of processes,
// and then only keeps house as the first process of a system does ([keepHouse]). The tests are its child.
func rename() (code int, over bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	switch os.Getenv(renamedBy) {
	case "name":
		// Whoever sets the variable by hand is not in a namespace the harness made: there the name and the accounts are the real computer's.
		if users, _ := os.ReadFile("/proc/self/uid_map"); !ownNamespace(string(users)) {
			_, _ = os.Stderr.WriteString("harness: " + renamedBy + " is set outside the namespace the harness makes. Unset it.\n")
			os.Exit(2)
		}
		if syscall.Sethostname([]byte(neutral)) != nil || ownProcesses() != nil {
			os.Exit(notRenamed)
		}
		// The right to do any of that ends here for the tests: nothing hands it on to the program started next.
		const setAmbient, clearAll = 47, 4
		if _, _, err := syscall.RawSyscall6(syscall.SYS_PRCTL, setAmbient, clearAll, 0, 0, 0, 0); err != 0 {
			os.Exit(notRenamed)
		}
		os.Exit(keepHouse())
	case "done":
		_ = os.Unsetenv(renamedBy)
		// The real name comes over a pipe, so no variable of any process holds it.
		pipe := os.NewFile(3, "names")
		renamed = json.NewDecoder(pipe).Decode(&real) == nil
		_ = pipe.Close()
		for _, name := range []string{"USER", "LOGNAME", "USERNAME"} {
			_ = os.Setenv(name, account)
		}
		return 0, false
	}
	real = realNames()
	read, write, err := os.Pipe()
	if err != nil {
		return 0, false
	}
	_ = json.NewEncoder(write).Encode(real)
	_ = write.Close()
	cmd := exec.Command("/proc/self/exe")
	cmd.Args = os.Args
	cmd.Env = append(os.Environ(), renamedBy+"=name")
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.ExtraFiles = os.Stdin, os.Stdout, os.Stderr, []*os.File{read}
	const mayAdminister = 21
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWUTS | syscall.CLONE_NEWNS | syscall.CLONE_NEWPID,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		AmbientCaps: []uintptr{mayAdminister},
		Pdeathsig:   syscall.SIGKILL,
	}
	err = cmd.Start()
	_ = read.Close()
	if err != nil {
		return 0, false
	}
	// go test tells only this process that the time is up.
	heard := make(chan os.Signal, 4)
	signal.Notify(heard, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		for s := range heard {
			_ = cmd.Process.Signal(s)
		}
	}()
	_ = cmd.Wait()
	signal.Stop(heard)
	if code = cmd.ProcessState.ExitCode(); code == notRenamed {
		return 0, false
	}
	if code < 0 {
		code = 2
	}
	return code, true
}

// notRenamed is how the process ends that could not set the name. No test ran in it.
const notRenamed = 86

// otherAccount has the system name this account person, for this process and its children alone. Nothing but the line of the account changes.
func otherAccount() error {
	text, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return err
	}
	id, found := strconv.Itoa(os.Getuid()), false
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	for i, line := range lines {
		// The name, the password, the user, the group, the full name, the home folder and the shell.
		if f := strings.Split(line, ":"); len(f) == 7 && f[2] == id {
			f[0], f[4], f[5] = account, "Person", "/home/"+account
			lines[i], found = strings.Join(f, ":"), true
		}
	}
	if !found {
		lines = append(lines, account+":x:"+id+":"+strconv.Itoa(os.Getgid())+":Person:/home/"+account+":/bin/sh")
	}
	file, err := os.CreateTemp("", "accounts")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, err = file.WriteString(strings.Join(lines, "\n") + "\n")
	if err = errors.Join(err, file.Chmod(0o644), file.Close()); err != nil {
		return err
	}
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return err
	}
	return syscall.Mount(file.Name(), "/etc/passwd", "", syscall.MS_BIND, "")
}

// keepHouse is the first process of the tests' own list of processes. It starts the tests, hands on what the process outside tells it, and takes leave of
// every process that ends, also of those whose parent ended before them, as the first process of a system has to. It returns how the tests ended. When
// it ends, the system ends whatever a test left running, a browser too.
func keepHouse() int {
	_ = os.Setenv(renamedBy, "done")
	heard := make(chan os.Signal, 8)
	signal.Notify(heard, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGINT)
	// The fourth file is the pipe with the real names, which the tests read.
	tests, err := syscall.ForkExec("/proc/self/exe", os.Args, &syscall.ProcAttr{Env: os.Environ(), Files: []uintptr{0, 1, 2, 3}})
	if err != nil {
		return notRenamed
	}
	go func() {
		for s := range heard {
			if s, ok := s.(syscall.Signal); ok {
				_ = syscall.Kill(tests, s)
			}
		}
	}()
	for {
		var status syscall.WaitStatus
		switch ended, err := syscall.Wait4(-1, &status, 0, nil); {
		case err == syscall.EINTR:
		case err != nil:
			return 2
		case ended != tests:
		case status.Exited():
			return status.ExitStatus()
		default:
			return 2
		}
	}
}

// ownProcesses gives this process and its children a list of processes and a table of accounts of their own.
func ownProcesses() error {
	// Nothing that is mounted from here on reaches the real computer.
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return err
	}
	// The list of processes is the one of this namespace. A server asks who else has a file open before it replaces the file, and it may not look
	// into a process outside. No test and no picture shows what else the person runs either.
	if err := syscall.Mount("proc", "/proc", "proc", syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC, ""); err != nil {
		return err
	}
	return otherAccount()
}

// ownNamespace reports whether a table of users is the one of the namespace the harness makes, which holds one user as itself. The system's own table
// holds them all.
func ownNamespace(users string) bool {
	f := strings.Fields(users)
	return len(f) == 3 && f[0] == f[1] && f[2] == "1"
}

// TestOnlyANamespaceOfItsOwnIsRenamed holds the harness to the namespace it makes.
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
	users, err := os.ReadFile("/proc/self/uid_map")
	if err != nil {
		t.Fatal(err)
	}
	if renamed && !ownNamespace(string(users)) {
		t.Errorf("The tests run under the other name with the table %q, which the rule would refuse.", users)
	}
}

// TestNothingSeesTheOtherProcesses holds that a test, the server and the browser see the processes of their own run and no others. A server asks who
// else has a file open before it replaces a damaged one, and a page that lists what runs must not show what else the person runs.
func TestNothingSeesTheOtherProcesses(t *testing.T) {
	if !renamed {
		t.Skip("This system gives the tests no run of their own.")
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err == nil {
			seen++
		}
	}
	// The first process of the run, the tests, the browser and whatever else the tests started: never the hundreds of a person's computer.
	if seen < 2 || seen > 80 {
		t.Errorf("The test sees %d processes. It should see those of its own run alone.", seen)
	}
	if first, err := os.ReadFile("/proc/1/cmdline"); err != nil || !strings.Contains(string(first), ".test") {
		t.Errorf("The first process of the run should be the harness itself: %q, %v", strings.ReplaceAll(string(first), "\x00", " "), err)
	}
	if os.Getpid() == 1 {
		t.Error("The tests are the first process of their run. A program whose parent ends before it would stay behind unburied.")
	}
}
