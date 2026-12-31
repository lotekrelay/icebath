package desktop

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	botdesktopv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1/botdesktopv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/proc"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func TestMain(m *testing.M) { harness.Main(m) }

const word = "the right word"

// sudo and manager stand in for the programs that change this computer. Neither runs anything.
const (
	sudo = `#!/bin/sh
echo "$@" >> "$(dirname "$0")/asked"
[ "$1" = "-n" ] && exit 1
read -r given
[ "$given" = "` + word + `" ] || { echo "Sorry, try again."; exit 1; }
echo "resolving dependencies..."
echo "installing tigervnc..."
for name in Xvnc xfwm4 xfce4-panel xfdesktop xfsettingsd dbus-run-session xauth xdpyinfo setxkbmap xprop; do
  printf '#!/bin/sh\nexit 1\n' > "$(dirname "$0")/$name"; chmod +x "$(dirname "$0")/$name"
done
`
	manager = "#!/bin/sh\necho 'This stand-in must not run.' >&2\nexit 9\n"
)

// bare leaves a test nothing of this computer's desktop programs: a PATH with the stand-ins and the few tools their scripts use.
func bare(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, script := range map[string]string{"sudo": sudo, "pacman": manager} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"sh", "dirname", "chmod", "sleep", "cat", "env"} {
		at, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(at, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

func start(t *testing.T, size style.Size, light bool, prepare func(string, link.Conn)) *harness.Rig {
	t.Helper()
	return harness.Start(t, harness.Options{Places: []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{Page()}}}, Size: size, Light: light, Prepare: prepare})
}

func status(r *harness.Rig) *botdesktopv1.Screen {
	r.T.Helper()
	now, err := botdesktopv1connect.NewDesktopServiceClient(r.Conn).Status(context.Background(), &botdesktopv1.StatusRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	return now
}

// ours fails the test unless the server finds the stand-in for a program, so that nothing of this computer can run in its place.
func ours(r *harness.Rig, dir, program string) {
	r.T.Helper()
	at, err := packagesv1connect.NewPackageServiceClient(r.Conn).Resolve(context.Background(), &packagesv1.ResolveRequest{Command: program})
	if err != nil {
		r.T.Fatal(err)
	}
	if at.GetPath() != filepath.Join(dir, program) {
		r.T.Fatalf("The server would run %s, not the stand-in in %s.", at.GetPath(), dir)
	}
}

// The page says what is missing, and the install shows its command and its output, asks for the sudo password when sudo does, fails with
// a wrong one and works with the right one.
func TestInstall(t *testing.T) {
	for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
		t.Run(name, func(t *testing.T) {
			dir := bare(t)
			r := start(t, size, false, nil)
			r.See("Not installed. Missing")
			ours(r, dir, "sudo")
			ours(r, dir, "pacman")
			if status(r).GetInstalled() {
				t.Fatal("The server finds the desktop's programs of this computer.")
			}
			r.Shot("desktop-missing-" + name)
			for i, given := range []string{"a wrong word", word} {
				r.Keys("i")
				r.See("Install what the desktop needs?")
				r.See("pacman -S")
				if i == 0 {
					r.Shot("desktop-install-question-" + name)
				}
				r.Keys("y")
				r.See("Enter the sudo password")
				if i == 0 {
					r.Shot("desktop-install-waits-" + name)
				}
				r.Keys("e")
				r.See("The sudo password")
				r.Type(given)
				if r.Shows(given) {
					t.Fatal("The sudo password shows.")
				}
				r.Shot(fmt.Sprintf("desktop-install-password-%s", name))
				r.Keys("enter")
				if i == 0 {
					r.See("Incorrect sudo password.")
					if r.Shows("Install the desktop failed") {
						t.Fatal("The failure stands on the page and in a notice.")
					}
					r.Gone("Enter the sudo password")
					r.Shot("desktop-install-failed-" + name)
				}
			}
			r.Until("the server to have the packages", func() bool { return status(r).GetInstalled() })
			r.See("The desktop's packages are installed.")
			r.See("installing tigervnc...")
			r.Shot("desktop-installed-" + name)
			if asked, _ := os.ReadFile(filepath.Join(dir, "asked")); strings.Contains(string(asked), "word") {
				t.Fatal("The password was an argument of a program.")
			}
			// What the stand-ins install cannot start, which the server says.
			r.Keys("s")
			r.See("exited during startup")
			if status(r).GetRunning() {
				t.Fatal("The desktop runs.")
			}
			t.Logf("The server says after the start that failed: %s", status(r).GetState())
			r.See("Stopped.")
			r.Shot("desktop-start-failed-" + name)
		})
	}
}

// An install that waits for the password ends when the person cancels it.
func TestCancel(t *testing.T) {
	dir := bare(t)
	r := start(t, harness.Wide, false, nil)
	r.See("Not installed. Missing")
	ours(r, dir, "sudo")
	ours(r, dir, "pacman")
	r.Keys("i")
	r.See("Install what the desktop needs?")
	r.Keys("y")
	r.See("Cancel the install")
	r.Keys("c")
	r.See("no sudo password provided")
	r.Gone("Cancel the install")
}

// display answers one picture of a screen the way an X server does, on a socket of the test.
func display(t *testing.T, path string, width, height int) {
	t.Helper()
	at, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { at.Close() })
	le := binary.LittleEndian
	go func() {
		for {
			conn, err := at.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				head := make([]byte, 12)
				if _, err := io.ReadFull(conn, head); err != nil {
					return
				}
				pad := func(n int) int { return (n + 3) / 4 * 4 }
				if _, err := io.CopyN(io.Discard, conn, int64(pad(int(le.Uint16(head[6:])))+pad(int(le.Uint16(head[8:]))))); err != nil {
					return
				}
				setup := make([]byte, 80)
				setup[0], setup[28] = 1, 1
				le.PutUint16(setup[6:], uint16((len(setup)-8)/4))
				le.PutUint32(setup[40:], 77)
				le.PutUint16(setup[60:], uint16(width))
				le.PutUint16(setup[62:], uint16(height))
				if _, err := conn.Write(setup); err != nil {
					return
				}
				if _, err := io.ReadFull(conn, make([]byte, 20)); err != nil {
					return
				}
				reply := make([]byte, 32+4*width*height)
				reply[0], reply[1] = 1, 24
				le.PutUint32(reply[4:], uint32(width*height))
				for y := range height {
					for x := range width {
						p := 32 + 4*(y*width+x)
						reply[p], reply[p+1], reply[p+2] = uint8(255*x/width), uint8(255*y/height), 90
						if y > height/4 && y < height/2 && x > width/8 && x < width/2 {
							reply[p], reply[p+1], reply[p+2] = 240, 240, 240
						}
					}
				}
				_, _ = conn.Write(reply)
			}()
		}
	}()
}

// launched makes the server see a desktop that runs: a process of the test in place of its launcher, with a screen of the test.
func launched(t *testing.T, dir string) *exec.Cmd {
	t.Helper()
	launcher := exec.Command("sleep", "600")
	launcher.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := launcher.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = launcher.Wait() }()
	t.Cleanup(func() { _ = syscall.Kill(-launcher.Process.Pid, syscall.SIGKILL) })
	born, ok := proc.StartTime(launcher.Process.Pid)
	if !ok {
		t.Fatal("The start of the stand-in cannot be read.")
	}
	folders, err := filepath.Glob(filepath.Join(dir, "profiles", "*"))
	if err != nil {
		t.Fatal(err)
	}
	screen := filepath.Join(t.TempDir(), "x")
	display(t, screen, 320, 200)
	for _, folder := range append(folders, dir) {
		at := filepath.Join(folder, "bot-desktop")
		if err := os.MkdirAll(at, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{"launcher.pid": fmt.Sprintf("%d %d", launcher.Process.Pid, born), "env": "DISPLAY=" + screen} {
			if err := os.WriteFile(filepath.Join(at, name), []byte(text+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return launcher
}

// A desktop that runs is looked at, taken over with a reason the agent reads, given back, given back for another person, and stopped.
func TestControl(t *testing.T) {
	for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
		t.Run(name, func(t *testing.T) {
			bare(t)
			r := start(t, size, name == "wide", func(dir string, _ link.Conn) { launched(t, dir) })
			r.See("Running. The agent is in control.")
			r.Keys("p")
			r.See("Picture,")
			r.Shot("desktop-running-" + name)
			r.Keys("t")
			r.See("Take over the agent's desktop")
			r.Type("Signing in")
			r.Shot("desktop-take-" + name)
			r.Keys("enter")
			r.See("You have control (Signing in)")
			r.Gone("Take over the agent's desktop")
			if lease := status(r).GetLease(); lease.GetHolder() != "human" || lease.GetReason() != "Signing in" {
				t.Fatalf("The server says %v", lease)
			}
			if r.Shows("Take a picture") {
				t.Fatal("A picture is offered, which the server does not take while a person has control.")
			}
			r.Keys("g")
			r.See("The agent is in control.")
			if status(r).GetLease().GetHolder() != "agent" {
				t.Fatal("The agent has no control.")
			}
			desk := botdesktopv1connect.NewDesktopServiceClient(r.Conn)
			if _, err := desk.Take(context.Background(), &botdesktopv1.TakeRequest{Viewer: "another", Reason: "Elsewhere"}); err != nil {
				t.Fatal(err)
			}
			r.See("A human has control (Elsewhere)")
			r.Keys("f")
			r.See("Give control back to the agent?")
			r.Keys("left", "enter")
			r.Until("the agent to have control", func() bool { return status(r).GetLease().GetHolder() == "agent" })
			r.See("Running. The agent is in control.")
			r.Keys("x")
			r.See("Stop the agent's desktop?")
			r.Keys("left", "enter")
			r.Until("the desktop to stop", func() bool { return !status(r).GetRunning() })
			r.Gone("Running. The agent")
		})
	}
}

// The agent's use of this computer's apps says in words what is there and what is not, and its checks and its install fail honestly.
func TestApps(t *testing.T) {
	for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
		t.Run(name, func(t *testing.T) {
			bare(t)
			r := start(t, size, name == "small", nil)
			r.See("Missing")
			r.Keys("2")
			r.See("Not installed")
			if n := strings.Count(r.Text(), "cua-driver"); size == harness.Small && n != 1 {
				t.Fatalf("The driver stands there %d times.", n)
			}
			r.Shot("apps-" + name)
			if size == harness.Small {
				r.Keys("enter")
			}
			r.See("No, its program is not")
			r.See("Not checked")
			r.Shot("apps-driver-" + name)
			r.Keys("c")
			r.See("The checks could not run")
			if size == harness.Small {
				r.Keys("esc")
			}
			r.See("Health")
			r.Keys("/")
			r.Type("Health")
			r.Keys("enter")
			if size == harness.Small {
				r.Keys("enter")
			}
			r.See("Install it with /programs")
			r.Shot("apps-checked-" + name)
			if size == harness.Small {
				r.Keys("esc")
			}
			r.Keys("/", "end", "ctrl+u")
			r.Type("cua")
			r.Keys("enter")
			if size == harness.Small {
				r.Keys("enter")
			}
			r.Until("the install to be offered", func() bool { return r.Shows("Install cua-driver") })
			r.Keys("i")
			r.See("Install failed")
			r.Shot("apps-install-failed-" + name)
			runs, err := packagesv1connect.NewPackageServiceClient(r.Conn).History(context.Background(), &packagesv1.HistoryRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if len(runs.GetRuns()) == 0 || runs.GetRuns()[0].GetOk() || runs.GetRuns()[0].GetNames()[0] != builtin {
				t.Fatalf("The server recorded %v", runs.GetRuns())
			}
			if _, err := configv1connect.NewConfigServiceClient(r.Conn).Get(context.Background(), &configv1.GetRequest{Key: driverSetting}); err != nil {
				t.Fatal("The server knows no setting for the driver: ", err)
			}
		})
	}
}
