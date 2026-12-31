package ground_test

import (
	"cmp"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// door stands between the window and its server. It refuses the one method a test names and passes on everything else.
type door struct {
	mu      sync.Mutex
	shut    string // The end of the method's path, such as "SessionService/Timeline".
	refused int    // How many calls it refused.
}

const busyStore = "The store is busy. Try again in a moment."

func (d *door) refuse(method string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.shut = method
}

func (d *door) refuses(path string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.shut == "" || !strings.HasSuffix(path, "."+d.shut) {
		return false
	}
	d.refused++
	return true
}

func (d *door) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.refused
}

// behind opens the window on another server, through a door.
func behind(t *testing.T) (*rig, *door) {
	t.Helper()
	server, err := url.Parse(harness.Other(t))
	if err != nil {
		t.Fatal(err)
	}
	var plain, over http.Protocols
	plain.SetHTTP1(true)
	plain.SetUnencryptedHTTP2(true)
	over.SetUnencryptedHTTP2(true)
	d, inner := &door{}, server.Host
	pass := &httputil.ReverseProxy{FlushInterval: -1, Transport: &http.Transport{Protocols: &over}, Rewrite: func(p *httputil.ProxyRequest) {
		p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = "http", inner, inner
	}}
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if !d.refuses(q.URL.Path) {
			pass.ServeHTTP(w, q)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"code":"resource_exhausted","message":"` + busyStore + `"}`))
	}))
	front.Config.Protocols = &plain
	front.Start()
	t.Cleanup(front.Close)
	t.Cleanup(front.CloseClientConnections)
	server.Host = strings.TrimPrefix(front.URL, "http://")

	model, project := harness.NewModel(t), newProject(t)
	r := &rig{harness.Start(t, harness.Options{Places: places(), Joins: true}), model, project}
	r.Save(server.String())
	r.Until("the other server", func() bool { return r.Link.Here().Remote() && r.Link.Here().Connected })
	model.Connect(t, r.Conn)
	return r, d
}

// TestFirstReadFails has the first read of each panel fail. The panel says why and not that there is nothing, the keyboard is where the
// person can go on, and trying again brings the panel and the keyboard with it.
func TestFirstReadFails(t *testing.T) {
	r, d := behind(t)
	r.field()
	r.say("Look at the project.")
	for _, c := range []struct {
		method string
		panel  thread.Panel
		about  string
		says   string // What the panel shows once it is read.
		never  string // What it would say if there were nothing.
		why    string // What the failure says, busyStore when empty.
		tab    bool   // Other facts stand beside what failed and have the keyboard, and Tab goes to the button.
	}{
		{"AgentService/ContextView", thread.Context, "", "What fills it", "has not cached", "", false},
		{"PromptService/Size", thread.Context, "prompt", "A new conversation here starts with", "None.", "", false},
		{"SessionService/Get", thread.Usage, "", "Model calls", "Nothing", "", false},
		{"SessionService/List", thread.Usage, "", "Model calls", "Nothing", "", false},
		{"SessionService/Timeline", thread.History, "", "Look at the project.", "no messages", "", false},
		{"SessionService/Prompts", thread.History, "", "Look at the project.", "no messages", "", false},
		{"SessionService/Jump", thread.History, "message 1", "Messages 1 to 2 of 2", "no longer", "", false},
		{"CheckpointService/List", thread.History, "checkpoints", "The server saves no checkpoint of the home folder", "No checkpoints", "", false},
		{"CheckpointService/Status", thread.History, "storage", "Nothing is stored yet.", "Nothing is stored yet.", "", true},
		{"WorkspaceService/List", thread.Folder, "files", "Files", "This folder is empty.", "", false},
		{"AgentService/Workdir", thread.Folder, "", "The shell is in", "None", "", true},
		{"ProcessService/Watch", thread.Processes, "", "Nothing runs in the background", "Nothing runs", "429", false},
	} {
		_, name, _ := strings.Cut(c.method, "/")
		t.Run(name, func(t *testing.T) {
			r.T = t
			d.refuse(c.method)
			r.show(c.panel, c.about)
			why := cmp.Or(c.why, "The store is busy.")
			r.See(why)
			r.Until("the end of the loading", func() bool { return !r.Shows("Loading") })
			text := r.Text()
			if c.panel == thread.History { // The conversation beside it shows the same message.
				text = strings.ReplaceAll(text, "Look at the project.", "")
			}
			if strings.Contains(text, c.never) {
				t.Errorf("A read that failed looks empty.\n%s", text)
			}
			if c.tab {
				r.Until("the keyboard in the panel", func() bool { return r.Focus() != "nothing" && !strings.HasPrefix(r.Focus(), "textbox Message") })
				r.TabTo("button", "Try again")
			} else {
				r.Until("the keyboard on the way out", func() bool { return r.Focus() == "button Try again" })
			}
			r.Shot("failed-" + strings.ToLower(name))
			before := d.count()
			r.Keys("enter")
			r.Until("another try", func() bool { return d.count() > before })
			r.Until("the button to be there again", func() bool { return r.Shows(why) && r.Shows("Try again") })
			r.TabTo("button", "Try again")
			d.refuse("")
			r.Keys("enter")
			r.Gone(why)
			r.See(c.says)
			r.Until("the keyboard in what was read", func() bool {
				return r.Focus() != "nothing" && r.Focus() != "button Try again" && !strings.HasPrefix(r.Focus(), "textbox Message")
			})
			if r.Shows("✕") {
				t.Errorf("Something still failed.\n%s", r.Text())
			}
			r.closed()
		})
		d.refuse("")
	}

	// The conversation works in the home folder of the other server's account. While nothing tells which one that is, the panel says only what
	// is sure.
	r.T = t
	d.refuse("WorkspaceService/Where")
	r.show(thread.History, "checkpoints")
	r.See("It never saves the home folder of its account as a whole.")
	r.Shot("checkpoints-home-unknown")
	d.refuse("")
}
