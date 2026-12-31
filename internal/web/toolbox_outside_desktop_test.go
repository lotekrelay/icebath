package web

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	botdesktopv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1/botdesktopv1connect"
	computerusev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/computeruse/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/computeruse/v1/computerusev1connect"
)

// outsideDecode draws a recording with the client's own decoder on a canvas, in parts of a size, and gives back the worst and the mean
// difference from the recording without any encoding.
const outsideDecode = `(async (name, step, files) => {
  const { Rfb } = await import('/webapp/js/toolbox/desktop/rfb.js')
  const bytes = text => Uint8Array.from(atob(text), c => c.charCodeAt(0))
  const draw = (all, step) => new Promise((resolve, reject) => {
    const canvas = document.createElement('canvas'); let pen, updates = 0
    const screen = {
      resize(w, h) { canvas.width = w; canvas.height = h; pen = canvas.getContext('2d', { willReadFrequently: true }) },
      put(x, y, w, h, d) { pen.putImageData(new ImageData(d, w, h), x, y) }, fill(x, y, w, h, r, g, b) { pen.fillStyle = 'rgb(' + r + ' ' + g + ' ' + b + ')'; pen.fillRect(x, y, w, h) },
      copy(a, b, x, y, w, h) { pen.drawImage(canvas, a, b, w, h, x, y, w, h) }, cursor() {},
      async picture(x, y, w, h, jpeg) { const i = await createImageBitmap(new Blob([jpeg], { type: 'image/jpeg' })); pen.drawImage(i, x, y); i.close() },
    }
    const rfb = new Rfb({ send() {}, screen, failed: why => reject(new Error(why)), drawn: () => { if (++updates === 2) resolve({ name: rfb.name, data: pen.getImageData(0, 0, canvas.width, canvas.height).data }) } })
    for (let i = 0; i < all.length; i += step) rfb.feed(all.subarray(i, i + step))
  })
  const want = await draw(bytes(files.raw), 65536), got = await draw(bytes(files[name]), step)
  let worst = 0, sum = 0
  for (let i = 0; i < want.data.length; i++) { const d = Math.abs(want.data[i] - got.data[i]); worst = Math.max(worst, d); sum += d }
  return { name: got.name, worst, mean: sum / want.data.length }
})`

// TestToolboxDesktopDecoder draws what a real Xvnc sent for one screen in each of its encodings, two updates on one connection, and compares
// every pixel with the same screen sent plain. It also takes damaged and hostile input.
func TestToolboxDesktopDecoder(t *testing.T) {
	r := open(t, options{Path: "desktop"})
	files := map[string]string{}
	for _, name := range []string{"raw", "rre", "hextile", "zrle", "tight", "jpeg"} {
		data, err := os.ReadFile(filepath.Join("testdata/outside_rfb", name+".bin"))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = base64.StdEncoding.EncodeToString(data)
	}
	var all []string
	for name, data := range files {
		all = append(all, quoted(name)+":"+quoted(data))
	}
	r.Eval(`void (window.recorded = {`+strings.Join(all, ",")+`})`, nil)
	for name := range files {
		for _, step := range []string{"1", "1000", "1000000"} {
			var got struct {
				Name        string
				Worst, Mean float64
			}
			r.Eval(outsideDecode+`(`+quoted(name)+`,`+step+`,window.recorded)`, &got)
			// JPEG gives up some of each color. Every other encoding keeps them all.
			if got.Name != "icebath:test" || name != "jpeg" && got.Worst != 0 || got.Mean > 4 {
				t.Errorf("%s in parts of %s: %+v", name, step, got)
			}
		}
	}
	var refused []string
	r.Eval(`(async () => {
	  const { Rfb } = await import('/webapp/js/toolbox/desktop/rfb.js'), out = []
	  const none = { resize() {}, put() {}, fill() {}, copy() {}, cursor() {}, picture: async () => {} }
	  const text = s => Uint8Array.from(s, c => c.charCodeAt(0))
	  const whole = Uint8Array.from(atob(window.recorded.zrle), c => c.charCodeAt(0)), bad = whole.slice(); bad.fill(255, 120, 400)
	  for (const parts of [[text('HTTP/1.1 400')], [text('RFB 003.008\n'), new Uint8Array([0, 0, 0, 0, 4]), text('Full')], [text('RFB 003.008\n'), new Uint8Array([1, 2])], [bad]]) {
	    let why = 'nothing'; const rfb = new Rfb({ send() {}, screen: none, failed: w => { why = w } }); for (const p of parts) rfb.feed(p); out.push(why)
	  }
	  return out
	})()`, &refused)
	if len(refused) != 4 || refused[1] != "Full" {
		t.Fatalf("The refusals are %q.", refused)
	}
	for _, why := range refused {
		if why == "nothing" {
			t.Errorf("Damaged input was taken: %q", refused)
		}
	}
}

// outsideNeeds skips a test that drives real programs this computer does not have.
func outsideNeeds(t *testing.T, programs ...string) {
	t.Helper()
	for _, name := range programs {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("%s is not on this computer.", name)
		}
	}
}

// TestToolboxDesktop starts a real desktop with its real server, watches it, takes control, types in a program that runs there, gives control
// back, loses it to another window, takes a picture and stops it.
func TestToolboxDesktop(t *testing.T) {
	outsideNeeds(t, "Xvnc", "xfwm4", "xfce4-panel", "xfdesktop", "xfsettingsd", "dbus-run-session", "xauth", "xdpyinfo", "setxkbmap", "xprop", "xterm")
	r := open(t, options{Path: "desktop"})
	client := botdesktopv1connect.NewDesktopServiceClient(r.Conn)
	state := func() *botdesktopv1.Screen { return ask(r, client.Status, &botdesktopv1.StatusRequest{}) }
	t.Cleanup(func() { ask(r, client.Stop, &botdesktopv1.StopRequest{Force: true}) })
	r.Press("Escape")
	r.Until("the state", `shown('.o-desk .dh .st')?.innerText === 'stopped' && `+outsideReady)
	r.Shot("desktop-stopped")
	r.Press("s")
	r.Within(90*time.Second, "the desktop", `shown('.o-desk .dh .st')?.innerText === 'running'`)
	r.Within(60*time.Second, "the picture", `Number(shown('canvas.o-screen')?.dataset.drawn) > 0 && shown('canvas.o-screen').width > 600`)
	painted := `(() => { const c = shown('canvas.o-screen'), d = c.getContext('2d').getImageData(0, 0, c.width, c.height).data, seen = new Set(); for (let i = 0; i < d.length; i += 400) seen.add(d[i] << 16 | d[i + 1] << 8 | d[i + 2]); return seen.size > 3 })()`
	r.Within(60*time.Second, "something drawn", painted)

	// A program on that desktop writes down what is typed into it.
	var env []string
	r.Eventually("the desktop's own variables", func() bool {
		_ = filepath.WalkDir(r.Dir, func(path string, d os.DirEntry, err error) error {
			if err == nil && d.Name() == "env" {
				if data, _ := os.ReadFile(path); strings.Contains(string(data), "XAUTHORITY=") {
					env = strings.Split(strings.TrimSpace(string(data)), "\n")
				}
			}
			return nil
		})
		return env != nil
	})
	typed := filepath.Join(scratch(t), "typed")
	terminal := exec.Command("xterm", "-u8", "-geometry", "80x24+480+280", "-e", "sh", "-c", "cat > "+typed)
	terminal.Env = append(env, "PATH="+os.Getenv("PATH"), "HOME="+filepath.Dir(typed), "LANG=C.UTF-8", "LC_ALL=C.UTF-8")
	if err := terminal.Start(); err != nil {
		t.Fatal(err)
	}
	keeper.started(terminal.Process.Pid)
	t.Cleanup(func() { _ = terminal.Process.Kill(); _ = terminal.Wait() })
	r.Eventually("the program", func() bool { _, err := os.Stat(typed); return err == nil })
	time.Sleep(time.Second)
	r.Shot("desktop-watching")

	// Nothing of the keyboard or the pointer goes there while the agent has control.
	r.Click(".page:not([hidden]) canvas.o-screen")
	r.Type("no")
	if r.Focused() != "" && strings.HasPrefix(r.Focused(), "The agent's desktop") {
		t.Fatal("The picture takes the focus while the agent has control.")
	}
	r.Press("t")
	r.Eventually("control", func() bool { return state().GetLease().GetHolder() == "human" })
	r.Until("the keyboard there", `document.activeElement === shown('canvas.o-screen') && shown('.o-controls').innerText.includes('takes it back')`)
	r.Click(".page:not([hidden]) canvas.o-screen")
	r.Type("icebath Was here ~é")
	r.Press("Tab", "Enter")
	arrives := func(want string) {
		t.Helper()
		var data []byte
		for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if data, _ = os.ReadFile(typed); string(data) == want {
				return
			}
		}
		t.Fatalf("The program on the desktop got %q, not %q.", data, want)
	}
	arrives("icebath Was here ~é\t\n")
	r.Shot("desktop-control")
	r.Press("Shift+Escape")
	r.Until("the way out", `document.activeElement.innerText.startsWith('Type on the desktop')`)
	r.Type("x")
	r.Reach("A text to type there")
	r.Type("sent in one piece")
	r.Press("Enter")
	r.Reach("Send a key")
	r.Press("Enter")
	r.Until("the keys", `document.querySelector('.menu')`)
	r.Press("Enter")
	arrives("icebath Was here ~é\t\nsent in one piece\n")
	// Another page of the client says that this window still has control.
	r.Visit("web")
	r.Until("the number beside the page", `shownAll('.side a').find(a => a.innerText.startsWith('Desktop'))?.querySelector('.n.need')?.innerText === '1'`)
	r.Visit("desktop")
	r.Within(30*time.Second, "the picture again", `!shown('.o-over') && shown('canvas.o-screen').checkVisibility()`)
	r.Reach("Give control back")
	r.Press("Enter")
	r.Eventually("the agent in control", func() bool { return state().GetLease().GetHolder() == "agent" })
	r.Until("no keyboard there", `shown('canvas.o-screen').tabIndex === -1`)

	// A picture of it, which only the agent's desktop gives.
	r.Press("p")
	r.Until("the picture", `shown('.o-shot img')?.naturalWidth > 100 && shown('.o-shot').getBoundingClientRect().bottom <= innerHeight + 1`)
	r.Shot("desktop-picture")

	r.Reach("Put it away")
	r.Press("Enter")
	r.Until("the picture away", `!shown('.o-shot')`)

	// Another window takes control from this one, whose view ends and says why.
	r.Press("t")
	r.Eventually("control", func() bool { return state().GetLease().GetHolder() == "human" })
	r.Press("Shift+Escape")
	p := outsidePassword(t, r, "desktop")
	p.Press("Escape")
	p.Within(60*time.Second, "the other view", `shown('.o-desk .dh .st')?.innerText === 'a person has control' && Number(shown('canvas.o-screen')?.dataset.drawn) > 0`)
	p.Press("t")
	p.Until("the question", `document.querySelector('[role=dialog]')?.innerText.includes('Take control from the other person?')`)
	p.Reach("Take control")
	p.Press("Enter")
	p.Until("control there", `shown('.o-desk .dh .st')?.innerText === 'you have control'`)
	r.Until("the end of this view", `shown('.o-over')?.innerText.includes('Another person took control')`)
	r.Shot("desktop-taken")
	r.Reach("Watch again")
	r.Press("Enter")
	r.Within(30*time.Second, "the view again", `!shown('.o-over')`)
	r.Reach("Give it back to the agent")
	r.Press("Enter")
	r.Reach("Give it back")
	r.Press("Enter")
	r.Eventually("the agent in control", func() bool { return state().GetLease().GetHolder() == "agent" })
	r.Reach("Stop it")
	r.Press("Enter")
	r.Until("the question", `document.querySelector('[role=dialog]')?.innerText.includes('Stop the desktop?')`)
	r.Reach("Stop it")
	r.Press("Enter")
	r.Within(30*time.Second, "the end", `shown('.o-desk .dh .st')?.innerText === 'stopped'`)
	if state().GetRunning() {
		t.Error("The desktop still runs.")
	}
}

// TestToolboxDesktopInstall installs what the desktop needs on a computer without it. The path holds stand-ins alone, so neither the real sudo
// nor a real package manager can be found first: the stand-in for sudo asks for a password and says what it would run.
func TestToolboxDesktopInstall(t *testing.T) {
	// The browser of the tests starts with the whole path.
	if _, err := chromium(); err != nil {
		t.Fatal(err)
	}
	dir := scratch(t)
	for _, name := range []string{"sh", "bash", "env", "cat", "git", "uname", "python3", "true"} {
		if path, err := exec.LookPath(name); err == nil {
			if err := os.Symlink(path, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, script := range map[string]string{
		"pacman": "echo the stand-in was called alone; exit 9\n",
		"sudo":   "[ \"$1\" = -n ] && exit 1\nread -r given\n[ \"$given\" = let-me-in-7 ] || { echo 'Sorry, try again.'; exit 1; }\nshift 3\necho \"would run: $*\"\necho 'error: target not found: tigervnc'\nexit 1\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	if found, err := exec.LookPath("sudo"); err != nil || filepath.Dir(found) != dir {
		t.Fatalf("sudo is %s, not the stand-in.", found)
	}
	r := open(t, options{Path: "desktop"})
	r.Press("Escape")
	r.Until("the state", `shown('.o-desk .dh .st')?.innerText === 'not installed'`)
	r.See("Xvnc")
	install := func() {
		t.Helper()
		r.Press("i")
		r.Until("the question", `document.querySelector('[role=dialog]')?.innerText.includes('sudo pacman')`)
		r.Reach("Install")
		r.Press("Enter")
		r.Until("the password", `shown('.ask.brackets input[type=password]')`)
	}
	install()
	r.Shot("desktop-install-password")
	r.Reach("Password for sudo")
	r.Type("let-me-in-7")
	r.Press("Enter")
	r.See("would run: pacman -S")
	r.See("target not found: tigervnc")
	r.Until("the failure", `shownAll('.outcome.bad').some(o => o.innerText.includes('Everything it said is in'))`)
	outsideNowhere(r.tab, "let-me-in-7")
	r.Shot("desktop-install-failed")
	install()
	r.Reach("Cancel")
	r.Press("Enter")
	r.See("no sudo password provided")

	p := outsidePassword(t, r, "desktop")
	p.Press("Escape")
	p.Until("the state", `shown('.o-desk .dh .st')?.innerText === 'not installed'`)
	p.Press("i")
	p.Until("the question", `document.querySelector('[role=dialog]')`)
	p.Reach("Install")
	p.Press("Enter")
	p.See("Open this page from the terminal")
	p.Shot("desktop-install-refused")
}

// TestToolboxComputerUse shows the driver of computer use, what its checks find on a computer without it, and what it needs.
func TestToolboxComputerUse(t *testing.T) {
	r := open(t, options{Path: "desktop?tab=computer"})
	r.Press("Escape")
	r.Until("the driver", `shownAll('.o-parts .grid tbody tr[data-row]').length > 0 && `+outsideReady)
	client := computerusev1connect.NewComputerUseServiceClient(r.Conn)
	status := ask(r, client.Status, &computerusev1.StatusRequest{})
	r.See(status.GetTitle())
	if status.GetInstalled() {
		t.Fatal("The isolated computer has the driver.")
	}
	r.See("not installed")
	r.Press("c")
	report := ask(r, client.Doctor, &computerusev1.DoctorRequest{})
	r.See("What the checks found")
	r.See(report.GetProblem())
	r.Shot("desktop-computer")
	outsidePassword(t, r, "desktop?tab=computer").See(status.GetTitle())
}
