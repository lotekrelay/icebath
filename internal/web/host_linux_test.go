package web

import (
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
)

// renamedBy names the variable that tells the test binary which half of the renaming it is in.
const renamedBy = "ICEBATH_WEB_TEST_RENAMED"

// rename runs the tests once more in a process for which this computer is called neutral, and returns how that process ended. The server, the
// terminal's client and the browser are its children, so none of them can read the real name. In that process it returns false, and realHost
// holds the real name. Where the system allows no such process it returns false as well, and host is not renamed.
func rename() (code int, over bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	switch os.Getenv(renamedBy) {
	case "name":
		// The right to set the name ends with the exec, because nothing hands it on any more.
		if syscall.Sethostname([]byte(neutral)) != nil {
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
		pipe := os.NewFile(3, "name")
		name, _ := io.ReadAll(pipe)
		_ = pipe.Close()
		realHost, renamed = string(name), true
		return 0, false
	}
	realHost, _ = os.Hostname()
	read, write, err := os.Pipe()
	if err != nil {
		return 0, false
	}
	_, _ = io.WriteString(write, realHost)
	_ = write.Close()
	cmd := exec.Command("/proc/self/exe")
	cmd.Args = os.Args
	cmd.Env = append(os.Environ(), renamedBy+"=name")
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.ExtraFiles = os.Stdin, os.Stdout, os.Stderr, []*os.File{read}
	const mayAdminister = 21
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWUTS,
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
