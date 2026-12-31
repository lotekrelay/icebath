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
// [Account], and returns how that process ended. The server and
// every program a test starts are its children, so none of them can read the real names. The user ID stays the
// same, and with it what belongs to whom. It returns false in that process, and where the system allows no such process.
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
		if syscall.Sethostname([]byte(Computer)) != nil || otherAccount() != nil {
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
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWUTS | syscall.CLONE_NEWNS,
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

// ownNamespace reports whether a process with this table of users (the text of /proc/self/uid_map) has a user namespace of its own, the kind
// [rename] makes: one user, mapped to itself. The system's own table maps every user, and renaming there would rename the real computer.
func ownNamespace(users string) bool {
	f := strings.Fields(users)
	return len(f) == 3 && f[0] == f[1] && f[2] == "1"
}

// otherAccount has the system name this account [Account], for this process and its children alone. Nothing but the line of the account changes.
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
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return err
	}
	return syscall.Mount(file.Name(), "/etc/passwd", "", syscall.MS_BIND, "")
}
