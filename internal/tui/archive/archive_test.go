package archive_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

// shears is a proxy in front of a server that cuts one answer short.
type shears struct {
	proxy *httputil.ReverseProxy
	// cut is the end of the path of the call to cut, and clean ends its answer as if it were complete instead of breaking the connection.
	cut   string
	clean bool
	after int // How many bytes of the answer pass.
	armed atomic.Bool
	did   atomic.Bool
}

func (s *shears) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.armed.Load() && strings.HasSuffix(r.URL.Path, s.cut) {
		s.did.Store(true)
		w = &short{ResponseWriter: w, left: s.after, clean: s.clean}
	}
	s.proxy.ServeHTTP(w, r)
}

type short struct {
	http.ResponseWriter
	left  int
	clean bool
}

func (w *short) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *short) Write(p []byte) (int, error) {
	if len(p) < w.left {
		w.left -= len(p)
		return w.ResponseWriter.Write(p)
	}
	_, _ = w.ResponseWriter.Write(p[:w.left])
	w.left = 0
	if !w.clean {
		panic(http.ErrAbortHandler)
	}
	return 0, io.ErrClosedPipe
}

// moves shows the moves this test drives, each with a key.
func moves(folder string) func(shell.Visit) element.Node {
	page := component.View(func(c *state.Ctx) element.Node {
		words := link.Words(c)
		create, save := archive.CreateBackup(c, nil), archive.SaveBackup(c, nil)
		commands := []ui.Command{ui.Do("Create", "c", create, archive.Backup{})}
		if made := create.State().Archive; made != nil {
			commands = append(commands, ui.Do("Save", "s", save, archive.Saving{Archive: made.GetPath(), Size: made.GetSize(), To: folder}))
		}
		ui.UseCommands(c, commands...)
		return ui.Page([]element.Node{ui.Buttons(false, commands...)}, archive.Show(words, create), archive.Show(words, save))
	})
	return func(shell.Visit) element.Node { return page() }
}

// TestCutStreamsFail holds every move to what it promises: an answer that ends before the message that ends the work is a failure, whether
// the connection breaks or the answer ends as if it were complete, and a file that did not come whole is not there.
func TestCutStreamsFail(t *testing.T) {
	for name, clean := range map[string]bool{"broken": false, "ended early": true} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			r := harness.Start(t, harness.Options{Joins: true, Places: []shell.Place{{ID: "moves", Title: "Moves", Letter: "m", Pages: []shell.Page{{ID: "moves", Title: "Moves", View: moves(folder)}}}}})
			address, err := url.Parse(harness.Other(t))
			if err != nil {
				t.Fatal(err)
			}
			credentials := address.User
			address.User = nil
			s := &shears{proxy: httputil.NewSingleHostReverseProxy(address), cut: "BackupService/Create", clean: clean, after: 200}
			s.proxy.FlushInterval = -1
			both, second := new(http.Protocols), new(http.Protocols) // The window and the server speak HTTP/2 without TLS.
			both.SetHTTP1(true)
			both.SetUnencryptedHTTP2(true)
			second.SetUnencryptedHTTP2(true)
			s.proxy.Transport = &http.Transport{Protocols: second}
			front := httptest.NewUnstartedServer(s)
			front.Config.Protocols = both
			front.Start()
			t.Cleanup(func() { // The window still follows streams through the proxy, and Close waits for each of them.
				_ = front.Config.Close()
				front.CloseClientConnections()
				front.Close()
			})
			through, _ := url.Parse(front.URL)
			through.User = credentials
			r.Save(through.String())
			// The window moves by itself, or offers to when the saved server answered while something kept it here.
			r.Until("the saved server", func() bool { return r.Link.Here().Remote() || r.Shows("Go back to it") })
			if !r.Link.Here().Remote() {
				r.TabTo("button", "Go back to it")
				r.Keys("enter")
			}
			r.Until("the window to move", func() bool { return r.Link.Here().Remote() })

			s.armed.Store(true)
			r.Keys("c")
			r.Until("the creation to end", func() bool { return r.Shows("✕") || r.Shows("The backup is complete") })
			if !s.did.Load() || r.Shows("The backup is complete") || !r.Shows("✕") {
				t.Fatalf("A creation whose answer was cut short passes for complete:\n%s", r.Text())
			}
			if !clean {
				r.See("The connection to the server broke before this finished.")
			}
			r.Shot("cut-create")

			s.armed.Store(false)
			r.Keys("c")
			r.See("The backup is complete")
			s.cut, s.after = "BackupService/Download", 300_000
			s.armed.Store(true)
			r.Keys("s")
			r.Until("the download to end", func() bool { return r.Shows("✕") || r.Shows("The backup is on this computer") })
			if r.Shows("The backup is on this computer") {
				t.Fatalf("A download that was cut short passes for complete:\n%s", r.Text())
			}
			if !clean {
				r.See("The connection to the server broke before this finished.")
			}
			r.Shot("cut-save")
			if left, _ := filepath.Glob(filepath.Join(folder, "*")); len(left) != 0 {
				t.Fatalf("The download left %v behind.", left)
			}
			if left, _ := os.ReadDir(folder); len(left) != 0 {
				t.Fatalf("The download left %d hidden files behind.", len(left))
			}
			s.armed.Store(false)
			r.Keys("s")
			r.See("The backup is on this computer")
		})
	}
}

func TestClean(t *testing.T) {
	for given, want := range map[string]string{"a\x1b[31mb": "a[31mb", "safe\u202egnp.exe": "safegnp.exe", "one\ntwo": "one two", "Grüße 😀": "Grüße 😀"} {
		if got := archive.Clean(given); got != want {
			t.Errorf("Clean(%q) is %q, not %q.", given, got, want)
		}
	}
}
