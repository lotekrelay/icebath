package harness

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// renamedBy names the variable that tells the test binary which half of the renaming it is in.
const renamedBy = "ICEBATH_TEST_RENAMED"

// rename runs the tests once more in a process for which this computer is called [Computer] and the account
// [Account], and which sees no process but its own, and returns how that process ended. The server and
// every program a test starts are its children, so none of them can read the real names or see what else runs on this computer. The user
// ID stays the same, and with it what belongs to whom. It returns false in that process, and where the system allows no such process.
//
// It takes three processes. This one stays outside and waits. The first one inside names the computer and the account, mounts the list
// of processes, and then only keeps house as the first process of a system does ([first]). The tests are its child.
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
		if syscall.Sethostname([]byte(Computer)) != nil || alone() != nil {
			os.Exit(notRenamed)
		}
		// The right to do any of that ends here for the tests: nothing hands it on to the program started next.
		const setAmbient, clearAll = 47, 4
		if _, _, err := syscall.RawSyscall6(syscall.SYS_PRCTL, setAmbient, clearAll, 0, 0, 0, 0); err != 0 {
			os.Exit(notRenamed)
		}
		os.Exit(first())
	case "done":
		_ = os.Unsetenv(renamedBy)
		for _, name := range []string{"USER", "LOGNAME", "USERNAME"} {
			_ = os.Setenv(name, Account)
		}
		return 0, false
	}
	cmd := exec.Command("/proc/self/exe")
	cmd.Args = os.Args
	cmd.Env = append(os.Environ(), renamedBy+"=name")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	const mayAdminister = 21
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWUTS | syscall.CLONE_NEWNS | syscall.CLONE_NEWPID,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		AmbientCaps: []uintptr{mayAdminister},
		Pdeathsig:   syscall.SIGKILL,
	}
	if cmd.Start() != nil {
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

// first is the first process of the tests' own list of processes. It starts the tests, hands on what the process outside tells it, and
// takes leave of every process that ends, also of those whose parent ended before them, as the first process of a system has to. It
// returns how the tests ended. When it ends, the system ends whatever a test left running.
func first() int {
	_ = os.Setenv(renamedBy, "done")
	heard := make(chan os.Signal, 8)
	signal.Notify(heard, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGINT)
	tests, err := syscall.ForkExec("/proc/self/exe", os.Args, &syscall.ProcAttr{Env: os.Environ(), Files: []uintptr{0, 1, 2}})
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

// alone gives this process and its children a list of processes and a table of accounts of their own.
func alone() error {
	// Nothing that is mounted from here on reaches the real computer.
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return err
	}
	// The list of processes is the one of this namespace. A server asks who else has a file open before it replaces the file, and it may
	// not look into a process outside. No test and no picture shows what else the person runs either.
	if err := syscall.Mount("proc", "/proc", "proc", syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC, ""); err != nil {
		return err
	}
	return otherAccount()
}

// ownNamespace reports whether a process with this table of users (the text of /proc/self/uid_map) has a user namespace of its own, the kind
// [rename] makes: one user, mapped to itself. The system's own table maps every user, and renaming there would rename the real computer.
func ownNamespace(users string) bool {
	f := strings.Fields(users)
	return len(f) == 3 && f[0] == f[1] && f[2] == "1"
}

// otherAccount has the system name this account [Account], for this process and its children alone. Nothing but the line of the account
// changes. [alone] calls it after it made every mount of this process its own.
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
			f[0], f[4], f[5] = Account, "Person", "/home/"+Account
			lines[i], found = strings.Join(f, ":"), true
		}
	}
	if !found {
		lines = append(lines, Account+":x:"+id+":"+strconv.Itoa(os.Getgid())+":Person:/home/"+Account+":/bin/sh")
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
	return syscall.Mount(file.Name(), "/etc/passwd", "", syscall.MS_BIND, "")
}
