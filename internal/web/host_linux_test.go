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

// rename runs the tests once more in a process for which this computer is called neutral and the account person, and returns how that process ended. The
// server, the terminal's client and the browser are its children, so none of them can read the real names. The user ID stays the same, and with it what
// belongs to whom. In that process it returns false, and real holds the real names. Where the system allows no such process it returns false as well,
// and nothing is renamed.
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
		// The right to set the name ends with the exec, because nothing hands it on any more.
		if syscall.Sethostname([]byte(neutral)) != nil || otherAccount() != nil {
			os.Exit(notRenamed)
		}
		const setAmbient, clearAll = 47, 4
		if _, _, err := syscall.RawSyscall6(syscall.SYS_PRCTL, setAmbient, clearAll, 0, 0, 0, 0); err != 0 {
			os.Exit(notRenamed)
		}
		_ = os.Setenv(renamedBy, "done")
		_ = syscall.Exec("/proc/self/exe", os.Args, os.Environ())
		os.Exit(notRenamed)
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
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWUTS | syscall.CLONE_NEWNS,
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
