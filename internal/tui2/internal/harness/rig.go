package harness

import (
	"bufio"
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// The sizes a page is looked at in.
var (
	Wide  = style.Size{W: 144, H: 44}
	Small = style.Size{W: 80, H: 24}
)

// patience is how long a test waits for the server. A dozen suites share a computer, and a turn of the agent that takes a second alone then
// takes half a minute.
const patience = time.Minute

// Options say what a test starts.
type Options struct {
	Places  []shell.Place                    // The places of the window. The first page of the first one shows.
	Size    style.Size                       // [Wide] when empty.
	Light   bool                             // The terminal has a light background.
	Taps    bool                             // The terminal tells when a key goes down and not when it is released, as older ones do.
	Joins   bool                             // The client connects as the program does and may move between servers ([Rig.Save]).
	Prepare func(dir string, conn link.Conn) // Fills the server before the window opens.

	Webapp bool // The server brings a web client and a port, so a browser can open it ([Arrive]). It is off, as in the program.

	// Browser opens the window's links. Nil records them for [Opened]. A test of a browser that does not start gives one that fails.
	Browser func(ctx context.Context, address string) error
}

// Rig is a window on an isolated server, driven like a person drives it.
type Rig struct {
	*utility.Harness
	T    *testing.T
	Link *link.Link
	Dir  string    // The settings folder.
	Conn link.Conn // Another client's connection to the server, to read back what the window did.

	commands []component.Command
}

// Start opens a window on a server of its own. Everything ends with the test.
func Start(t *testing.T, o Options) *Rig {
	t.Helper()
	r := &Rig{T: t, Dir: Home(t)}
	ctx, cancel := context.WithCancel(context.Background()) // The server lives as long as the test.
	t.Cleanup(cancel)
	server := icebath.ServerOptions{Dir: r.Dir, Private: !o.Webapp}
	if o.Webapp {
		server.Webapp = webapp
	}
	connect := func(ctx context.Context, client icebath.ClientOptions) (*icebath.Client, error) {
		return icebath.Connect(ctx, icebath.ConnectOptions{Dir: r.Dir, Client: client, Server: server, Recheck: time.Second})
	}
	if !o.Joins {
		server, err := icebath.Start(ctx, server)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = server.Stop() })
		reader, err := server.Client(ctx, icebath.ClientOptions{Label: icebath.Label{Name: "test-reader"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = reader.Close() })
		r.Conn, connect = reader.Conn(), server.Client
	}
	if o.Prepare != nil {
		if r.Conn == nil {
			t.Fatal("Prepare needs a server before the window opens, which a client that joins one does not have.")
		}
		o.Prepare(r.Dir, r.Conn)
	}
	if o.Browser == nil {
		o.Browser = browse
	}
	file, err := link.File()
	if err != nil {
		t.Fatal(err)
	}
	if r.Link, err = link.Open(ctx, link.Options{Connect: connect, File: file, Browser: o.Browser}); err != nil {
		t.Fatal(err)
	}
	if r.Conn == nil {
		r.Conn = r.Link.Client().Conn()
	}
	if len(o.Places) > 0 {
		o.Places = slices.Clone(o.Places)
		own := o.Places[0].Commands
		o.Places[0].Commands = func(c *state.Ctx, nav shell.Nav) []component.Command {
			r.commands = ui.Commands(c)
			if own == nil {
				return nil
			}
			return own(c, nav)
		}
	}
	registry, err := shell.New(o.Places...)
	if err != nil {
		t.Fatal(err)
	}
	if o.Size.Empty() {
		o.Size = Wide
	}
	can := app.Capabilities{ColorProfile: app.ProfileTrueColor, MouseSGR: true, UnicodeCore: true, OSC52: true, KittyKeyboard: !o.Taps, Name: "test", Scheme: style.Dark}
	if o.Light {
		can.Scheme = style.Light
	}
	t.Cleanup(func() { _ = r.Link.Close() })
	r.Harness = utility.Render(t, shell.Root(r.Link, registry), &utility.Options{Options: app.Options{Size: o.Size, Theme: ui.Seed(ui.System, can.Scheme), Capabilities: &can}})
	t.Cleanup(func() { r.Unmount() })
	r.Advance(200 * time.Millisecond)
	return r
}

// Until runs the window until ok returns true, and fails the test with the screen when it never does.
func (r *Rig) Until(what string, ok func() bool) {
	r.T.Helper()
	for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		r.Advance(50 * time.Millisecond)
		if ok() {
			r.Advance(50 * time.Millisecond)
			return
		}
	}
	r.T.Fatalf("Waited for %s. The screen shows:\n%s", what, r.Text())
}

// See waits until the screen shows text.
func (r *Rig) See(text string) {
	r.T.Helper()
	r.Until("the text "+text, func() bool { return r.Shows(text) })
}

// Gone waits until the screen no longer shows text.
func (r *Rig) Gone(text string) {
	r.T.Helper()
	r.Until("the text to go: "+text, func() bool { return !r.Shows(text) })
}

// Shows reports whether the screen shows text now.
func (r *Rig) Shows(text string) bool { return strings.Contains(r.Text(), text) }

// Text returns the screen, one line per row, without the processor and the kernel of this computer.
func (r *Rig) Text() string {
	var out strings.Builder
	for _, line := range r.rows() {
		out.WriteString(strings.TrimRight(discreet(line), " ") + "\n")
	}
	return out.String()
}

// rows returns the screen as it is, one line per row.
func (r *Rig) rows() []string {
	b := r.Screen()
	var out []string
	for y := range b.H {
		out = append(out, b.Row(y))
	}
	return out
}

// Keys presses each key in turn.
func (r *Rig) Keys(patterns ...string) {
	for _, pattern := range patterns {
		r.Press(pattern)
		r.Advance(50 * time.Millisecond)
	}
}

// Go opens a page by its title the way a person does it from the keyboard: Ctrl+K, the title, Enter.
func (r *Rig) Go(title string) {
	r.T.Helper()
	r.Keys("ctrl+k")
	r.Type(title)
	r.Until("the page "+title+" in the search", func() bool {
		_, below, found := strings.Cut(r.Text(), "Pages")
		return found && strings.Contains(below, title)
	})
	r.Keys("enter")
}

// Commands returns the commands that work where the person is, as help lists them: those of the dialog on top, or of the page, with those of
// the window.
func (r *Rig) Commands() []component.Command { return r.commands }

// Focused returns what has the keyboard, nil when nothing does.
func (r *Rig) Focused() *element.Host { return r.Root().Read(app.ActiveElement) }

// Focus describes what has the keyboard: its role and its label.
func (r *Rig) Focus() string {
	host := r.Focused()
	if host == nil {
		return "nothing"
	}
	return strings.TrimSpace(host.Role() + " " + host.Label())
}

// TabTo presses Tab until what has the keyboard has the role and the label, and fails when it never does. It is how a test proves that a
// control can be reached without a mouse.
func (r *Rig) TabTo(role, label string) {
	r.T.Helper()
	var seen []string
	for range 60 {
		if host := r.Focused(); host != nil && host.Role() == role && host.Label() == label {
			return
		}
		seen = append(seen, r.Focus())
		r.Keys("tab")
	}
	r.T.Fatalf("Tab never reached the %s %q. It passed: %s\n%s", role, label, strings.Join(seen, " > "), r.Text())
}

// Reach presses Tab until a full round and returns every stop, so a test can compare them with the controls on screen. The round is over
// at any control it passed, since the first one is gone when the page draws its list anew meanwhile.
func (r *Rig) Reach() []string {
	var stops []string
	var passed []*element.Host
	for range 80 {
		stops, passed = append(stops, r.Focus()), append(passed, r.Focused())
		r.Keys("tab")
		if slices.Contains(passed, r.Focused()) {
			break
		}
	}
	return stops
}

// Shot saves the screen as shots/<name>.png under the folder ICEBATH_SHOTS names, and nothing when it is not set.
func (r *Rig) Shot(name string) {
	r.T.Helper()
	dir := shots
	if dir == "" {
		return
	}
	r.MoveMouse(style.Point{Y: r.Screen().H / 2}) // The left margin, where nothing lights up and no notice is held on screen by it.
	r.Advance(50 * time.Millisecond)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.T.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		r.T.Fatal(err)
	}
	defer f.Close()
	cell := image.Pt(10, 20)
	if err := png.Encode(f, covered(r.Root().Image(cell), r.rows(), cell)); err != nil {
		r.T.Fatal(err)
	}
}

var shots = os.Getenv("ICEBATH_SHOTS")

// Other starts another icebath server in a process and a settings folder of its own, which brings a web client too, and returns the address a profile saves to use it.
func Other(t *testing.T) string {
	t.Helper()
	address, _ := Ending(t)
	return address
}

// Ending is [Other] with a function that ends the server, for a test of a server that goes away.
func Ending(t *testing.T) (address string, end func()) {
	t.Helper()
	if !ready {
		t.Fatal("The package lacks func TestMain(m *testing.M) { harness.Main(m) }.")
	}
	root, err := filepath.EvalSymlinks(scratch(t))
	if err != nil {
		t.Fatal(err)
	}
	const token = "harness-token-0123456789"
	program := child(t, root, served+"="+filepath.Join(root, "server"), "ICEBATH_SERVER_TOKEN="+token)
	program.Stderr = os.Stderr
	in, err := program.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := program.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	end = func() {
		once.Do(func() {
			_ = in.Close()
			_ = program.Wait()
		})
	}
	t.Cleanup(end)
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal("The other server did not start: ", err)
	}
	host := strings.TrimPrefix(strings.TrimSpace(line), "http://")
	return "http://icebath:" + token + "@" + strings.TrimSuffix(host, "/"), end
}

// child returns this test binary as a process whose homes all lie under root.
func child(t *testing.T, root string, env ...string) *exec.Cmd {
	t.Helper()
	program := exec.Command(os.Args[0])
	program.Dir = filepath.Join(root, work)
	if err := os.MkdirAll(program.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	program.Env = append(os.Environ(), env...)
	for name, folder := range homes {
		if err := os.MkdirAll(filepath.Join(root, folder), 0o700); err != nil {
			t.Fatal(err)
		}
		program.Env = append(program.Env, name+"="+filepath.Join(root, folder))
	}
	return program
}

// Program returns the program a package gave [Main], to run in a process of its own with homes of its own.
func Program(t *testing.T) *exec.Cmd {
	t.Helper()
	root, err := filepath.EvalSymlinks(scratch(t))
	if err != nil {
		t.Fatal(err)
	}
	return child(t, root, ran+"="+root)
}

// Save has the default profile use the server at address, as /server connect does. A window started with Joins moves there.
func (r *Rig) Save(address string) {
	r.T.Helper()
	if err := icebath.Save(r.Dir, "default", address); err != nil {
		r.T.Fatal(err)
	}
}

// Move saves the server at address like Save and waits until the window works there. A server that was slow to answer, or work that held the
// move, leaves the window where it is until the person goes back to the saved server, which Move then does as they would.
func (r *Rig) Move(address string) {
	r.T.Helper()
	r.Save(address)
	r.Until("the move to another server", func() bool {
		here := r.Link.Here()
		if here.Reach.Fell != "" && here.Reach.Answers {
			r.T.Logf("The window stayed behind at first: %s", here.Reach.Why)
			if err := r.Link.Return(r.T.Context()); err != nil {
				r.T.Logf("Going back to the saved server: %v", err)
			}
		}
		return here.Remote() && here.Connected
	})
}
