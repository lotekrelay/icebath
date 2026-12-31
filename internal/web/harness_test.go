package web

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
)

// serve runs a server for dir until its standard input closes. The first line it prints is its address.
func serve(dir string) int {
	files, err := Files()
	if over := os.Getenv(servedBy + "_OVER"); err == nil && over != "" {
		files = overlay{files, os.DirFS(over)}
	}
	if err == nil {
		// Every home of this process was isolated by the test that started it, and is checked again before a server touches anything.
		err = within(filepath.Dir(dir))
	}
	var server *icebath.Server
	if err == nil {
		server, err = icebath.Start(context.Background(), icebath.ServerOptions{Dir: dir, Dedicated: true, Listen: os.Getenv(servedBy + "_AT"), Webapp: files})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "harness:", err)
		return 1
	}
	fmt.Println(server.Address())
	var one [1]byte
	_, _ = os.Stdin.Read(one[:])
	if err := server.Stop(); err != nil {
		return 1
	}
	return 0
}

// overlay is the client's files with files of a test over them, such as pages that exist for tests alone.
type overlay struct {
	fs.FS
	over fs.FS
}

func (o overlay) Open(name string) (fs.File, error) {
	if f, err := o.over.Open(name); err == nil {
		return f, nil
	}
	return o.FS.Open(name)
}

// options say what a test starts.
type options struct {
	Fixtures bool         // The pages in testdata/fixtures take the place of the client's own: a conversation, and one page of each kind.
	Prepare  func(r *rig) // Fills the server before the window opens.
	Launch   url.Values   // What the terminal hands over besides the ticket: to, arg, session, draft and the rest.
	Door     bool         // The window opens without a launch, at the door.
	Path     string       // Where the window goes after the launch, such as "general/agent?show=changed".
	Light    bool         // The system asks for a light window.
	Phone    bool         // The window has the size of a phone.
}

// terminal is the window of the terminal client that opened the browser.
var terminal = icebath.ClientOptions{Label: icebath.Label{Name: "test-terminal", Kind: icebath.KindTUI}, Answers: true}

// rig is a window of the web client on an isolated server, driven like a person drives it.
type rig struct {
	*tab
	Dir      string
	Address  string
	Terminal *icebath.Client // The window that opened the browser.
	Conn     *connect.Client // The same window's connection, to read back what the browser did.
	over     string          // The folder with the files of the test that lie over the client's own.
	server   *exec.Cmd
	alive    io.Closer
}

// open starts a server and a browser window on it. Everything ends with the test.
func open(t *testing.T, o options) *rig {
	t.Helper()
	root := scratch(t)
	if err := isolate(root, func(name, value string) error { t.Setenv(name, value); return nil }); err != nil {
		t.Fatal(err)
	}
	dir, err := icebath.Home()
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{Dir: dir}
	if o.Fixtures {
		if r.over, err = filepath.Abs("testdata/fixtures"); err != nil {
			t.Fatal(err)
		}
	}
	r.start(t, "127.0.0.1:0")
	t.Cleanup(r.stop)
	r.attach(t, terminal)
	if o.Prepare != nil {
		r.tab = &tab{t: t}
		o.Prepare(r)
	}
	r.tab = newTab(t)
	r.Size(1440, 900)
	if o.Phone {
		r.Size(390, 844)
	}
	r.Light(o.Light)
	if o.Door {
		if _, err := webappv1connect.NewWebappServiceClient(r.Conn).Turn(t.Context(), &webappv1.TurnRequest{On: true}); err != nil {
			t.Fatal(err)
		}
		r.Go("http://" + r.Address + "/webapp/" + o.Path)
		return r
	}
	r.Go(r.LaunchURL(o.Launch))
	r.Until("the window", "document.querySelector('.app .page:not([hidden])')")
	if o.Path != "" {
		r.Visit(o.Path)
	}
	return r
}

// start runs a server for the test's folder in a process of its own.
func (r *rig) start(t *testing.T, address string) {
	t.Helper()
	r.server = exec.Command(os.Args[0])
	// A server in a test binary keeps no sessions in the folder its process started with, so that one is another.
	started := filepath.Join(filepath.Dir(r.Dir), "started")
	r.server.Env = append(os.Environ(), servedBy+"="+r.Dir, servedBy+"_AT="+address, servedBy+"_OVER="+r.over, "ICEBATH_HOME="+started)
	// It works in a folder of its own, so an agent a test starts never works on this repository.
	r.server.Dir = filepath.Join(filepath.Dir(r.Dir), "work")
	if err := os.MkdirAll(r.server.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var said strings.Builder
	r.server.Stderr = &said
	in, err := r.server.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.server.Start(); err != nil {
		t.Fatal(err)
	}
	keeper.started(r.server.Process.Pid)
	r.alive = in
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		_ = r.server.Wait()
		t.Fatalf("The server did not start: %s", said.String())
	}
	r.Address = strings.TrimSpace(line)
}

func (r *rig) attach(t *testing.T, o icebath.ClientOptions) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	client, err := icebath.Local(ctx, r.Dir, o)
	if err != nil {
		t.Fatal(err)
	}
	r.Terminal, r.Conn = client, client.Conn()
}

// detach closes the terminal's window, as a person does who quits it.
func (r *rig) detach() {
	if r.Terminal != nil {
		_, _ = agentv1connect.NewAgentServiceClient(r.Conn).Depart(context.Background(), &agentv1.DepartRequest{})
		_ = r.Terminal.Close()
	}
	r.Terminal, r.Conn = nil, nil
}

func (r *rig) stop() {
	r.detach()
	_ = r.alive.Close()
	_ = r.server.Wait()
}

// Restart stops the server and starts another one for the same folder at the same address, as an update does.
func (r *rig) Restart() {
	r.t.Helper()
	address := r.Address
	r.stop()
	r.start(r.t, address)
	r.attach(r.t, terminal)
}

// LaunchURL asks the server for a link that signs the browser in, as "Open in browser" does, and adds what the terminal hands over.
func (r *rig) LaunchURL(more url.Values) string {
	r.t.Helper()
	launched, err := webappv1connect.NewWebappServiceClient(r.Conn).Launch(r.t.Context(), &webappv1.LaunchRequest{})
	if err != nil {
		r.t.Fatal(err)
	}
	if len(more) == 0 {
		return launched.GetUrl()
	}
	return launched.GetUrl() + "&" + more.Encode()
}

// Visit goes to a page of the client by its address, inside the window.
func (r *rig) Visit(path string) {
	r.t.Helper()
	r.Eval("import('/webapp/js/core/router.js').then(m => { m.go('/webapp/"+path+"') })", nil)
}

// ask calls one method of the server from the terminal's window and fails the test when it fails.
func ask[Request, Response any](r *rig, call func(context.Context, *Request) (*Response, error), request *Request) *Response {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	response, err := call(ctx, request)
	if err != nil {
		r.t.Fatal(err)
	}
	return response
}

// Eventually waits until the server's state is what a test expects.
func (r *rig) Eventually(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
		if ok() {
			return
		}
	}
	r.Shot("failed-" + strings.ReplaceAll(r.t.Name(), "/", "-"))
	r.t.Fatalf("The server never had %s. The page shows:\n%s", what, r.text())
}
