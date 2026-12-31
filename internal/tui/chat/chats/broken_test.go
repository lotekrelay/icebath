package chats_test

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// refuser stands between a window and its server. It refuses the methods a test names, holds one back, and passes on everything else.
type refuser struct {
	mu      sync.Mutex
	refused []string // The last parts of the paths, such as "SessionService/Inventory".
	held    string   // The method whose next call waits, empty for none.
	reached chan struct{}
	gate    chan struct{}
}

// hold keeps the next call of a method waiting until release runs. reached is closed as the call arrives.
func (f *refuser) hold(method string) (reached <-chan struct{}, release func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held, f.reached, f.gate = method, make(chan struct{}), make(chan struct{})
	return f.reached, sync.OnceFunc(func() { close(f.gate) })
}

// wait keeps a call to path waiting when its method is held.
func (f *refuser) wait(path string) {
	f.mu.Lock()
	held := f.held != "" && strings.HasSuffix(path, "."+f.held)
	if held {
		f.held = ""
		close(f.reached)
	}
	f.mu.Unlock()
	if held {
		<-f.gate
	}
}

const busyStore = "The store is busy. Try again in a moment."

func (f *refuser) refuse(methods ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refused = methods
}

func (f *refuser) refuses(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, method := range f.refused {
		if strings.HasSuffix(path, "."+method) {
			return true
		}
	}
	return false
}

// behind opens the window on a server of its own through a refuser.
func behind(t *testing.T, o harness.Options) (*harness.Rig, *refuser) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	o.Joins = true
	r := start(t, nil, o)
	address, _ := serve(t, root)
	server, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	var plain, over http.Protocols
	plain.SetHTTP1(true)
	plain.SetUnencryptedHTTP2(true)
	over.SetUnencryptedHTTP2(true)
	f, inner := &refuser{}, server.Host
	pass := &httputil.ReverseProxy{FlushInterval: -1, Transport: &http.Transport{Protocols: &over}, Rewrite: func(p *httputil.ProxyRequest) {
		p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = "http", inner, inner
	}}
	door := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		f.wait(q.URL.Path)
		if !f.refuses(q.URL.Path) {
			pass.ServeHTTP(w, q)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"code":"resource_exhausted","message":"` + busyStore + `"}`))
	}))
	door.Config.Protocols = &plain
	door.Start()
	t.Cleanup(door.Close)
	t.Cleanup(door.CloseClientConnections)
	server.Host = strings.TrimPrefix(door.URL, "http://")
	r.Save(server.String())
	r.Until("the other server", func() bool { return r.Link.Here().Remote() && r.Link.Here().Connected })
	keep(t, r.Conn, usual()...)
	return r, f
}

// TestRecapSaysWhatFailed has one reading of Recap fail at a time. Its section says so and can be read again, and the others stay.
func TestRecapSaysWhatFailed(t *testing.T) {
	r, f := behind(t, harness.Options{})
	r.Keys("alt+l")
	pick(r, "Release notes")
	r.Keys("enter")
	r.See("TRANSCRIPT " + notes)
	r.Keys("esc")
	field(r)
	whole := map[string]string{"SessionService/Recap": "The sprocket release adds two gears.", "AgentService/Visit": "2 messages, 1 from you", "SessionService/Inventory": "Warnings"}
	for method, lost := range whole {
		f.refuse(method)
		r.Keys("alt+x")
		r.See(busyStore)
		r.Until("the end of the loading", func() bool { return !r.Shows("Loading") })
		_, panel, _ := strings.Cut(r.Text(), "Start over")
		for other, has := range whole {
			if shows := strings.Contains(panel, has); shows != (other != method) && other != "SessionService/Recap" {
				t.Fatalf("Without %s the part of %s shows: %v\n%s", method, other, shows, r.Text())
			}
		}
		for _, title := range []string{"Last said", "The whole conversation", "What it works with"} {
			r.See(title)
		}
		if n := strings.Count(panel, busyStore); n != 1 {
			t.Fatalf("The failure of %s is said %d times.\n%s", method, n, r.Text())
		}
		_, name, _ := strings.Cut(method, "/")
		r.Shot("recap-without-" + strings.ToLower(name))
		r.TabTo("button", "Try again")
		f.refuse()
		r.Keys("enter")
		r.Gone(busyStore)
		r.See(lost)
		r.Keys("esc")
		field(r)
	}
}

// TestListSaysWhatFailed has the list open without what runs, without the conversations, and has the line about lost replies fail.
func TestListSaysWhatFailed(t *testing.T) {
	r, f := behind(t, harness.Options{})
	f.refuse("AgentService/Roster")
	r.Keys("alt+l")
	onList(r)
	r.See("What runs could not be read. The store")
	r.See("Plan the garden")
	r.Shot("list-without-roster")
	r.TabTo("button", "Try again")
	f.refuse()
	r.Keys("enter")
	r.Gone("What runs could not be read.")
	onListAgain(r)

	r.Keys("esc")
	field(r)
	f.refuse("SessionService/List")
	r.Keys("alt+l")
	r.See("The conversations could not be read.")
	if r.Shows("No conversations") {
		t.Fatal("A list that failed looks empty.\n" + r.Text())
	}
	r.Shot("list-failed")
	r.TabTo("button", "Try again")
	f.refuse("SessionService/Lost")
	r.Keys("enter")
	r.Gone("The conversations could not be read.")
	onListAgain(r)
	pick(r, "Release notes")
	r.Keys("enter")
	r.See("Whether a reply was lost could not be read.")
	field(r)
	r.Shot("lost-failed")
	r.TabTo("button", "Try again")
	f.refuse()
	r.Keys("enter")
	r.Gone("Whether a reply was lost could not be read.")
}

// onListAgain goes to the list from a button beside it.
func onListAgain(r *harness.Rig) {
	r.T.Helper()
	r.Until("the list", func() bool { return r.Focus() == "listbox Conversations" || press(r, "tab") })
	onList(r)
}

// TestQuestionsInOtherWindows looks at the questions and the refusals of the list on a light terminal and in a small one.
func TestQuestionsInOtherWindows(t *testing.T) {
	for name, o := range map[string]harness.Options{"light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			model := harness.NewModel(t)
			release := make(chan struct{})
			defer close(release)
			model.On("slow work", harness.Say{Text: "It took a while.", Until: release})
			r := open(t, model, o)
			r.Keys("d")
			r.See("The conversation goes for good")
			r.Shot("delete-" + name)
			r.Keys("esc")
			onList(r)

			folder := t.TempDir()
			export := func() {
				r.Keys("e")
				r.Until("the formats", func() bool { return strings.HasPrefix(r.Focus(), "radio") })
				fill(r, "Folder", folder)
				agree(r, "Export")
			}
			export()
			r.See("Exported Fix")
			onList(r)
			export()
			r.See("already exists")
			r.See("Replace a file that is there") // The way out stands beside the refusal, also in a small window.
			r.Shot("export-refused-" + name)
			r.Keys("esc")
			onList(r)
			r.Keys("r", "end", "ctrl+u")
			r.Type("Release notes")
			r.Keys("enter")
			r.See("already has the title")
			r.Shot("rename-refused-" + name)
			r.Keys("esc")
			onList(r)

			r.Keys("n")
			field(r)
			r.Type("slow work please")
			r.Keys("enter")
			r.Until("a running reply", func() bool { return len(busy(r)) == 1 })
			slow := busy(r)[0].GetSessionId()
			r.Keys("alt+l")
			if name == "light" { // The list stood open beside the conversation, and the key closed it.
				r.Keys("alt+l")
			}
			onList(r)
			r.Until("the row of the reply", func() bool { return strings.HasPrefix(selected(r), "slow work") || press(r, "home") })
			r.Keys("d")
			r.See("Delete slow work")
			agree(r, "Delete")
			r.See("Clear what blocks it") // A notice can lie over the end of the title in a small window.
			r.Shot("blocked-" + name)
			r.Keys("esc")
			onList(r)
			get(t, r.Conn, slow)
		})
	}
}

// TestImportStaysInItsProfile moves the window to another profile while an import uploads. The conversations go to the profile the person
// started it in.
func TestImportStaysInItsProfile(t *testing.T) {
	r, f := behind(t, harness.Options{})
	if _, err := profilev1connect.NewProfileServiceClient(r.Conn).Create(background(t), &profilev1.CreateRequest{Name: "other"}); err != nil {
		t.Fatal(err)
	}
	held := func(profile string) bool {
		t.Helper()
		got, err := service(r.Conn).List(background(t), &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Profile: profile, IncludeArchived: true, IncludeEmpty: true}})
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(got.GetSessions(), func(s *sessionsv1.Session) bool { return s.GetId() == garden })
	}
	folder := t.TempDir()
	r.Keys("alt+l")
	pick(r, "Plan the garden")
	r.Keys("e")
	r.Until("the formats", func() bool { return strings.HasPrefix(r.Focus(), "radio") })
	r.Keys("down")
	fill(r, "Folder", folder)
	agree(r, "Export")
	r.See("Exported Plan the garden")
	if _, err := service(r.Conn).Delete(background(t), &sessionsv1.DeleteRequest{Id: garden, Profile: "default"}); err != nil {
		t.Fatal(err)
	}
	onList(r)
	if held("default") || held("other") {
		t.Fatal("The conversation is still there.")
	}

	reached, release := f.hold("SessionService/Upload")
	defer release()
	r.Keys("i")
	r.See("Import an export")
	r.Type(files(t, folder)[0])
	r.Keys("enter")
	r.Until("the upload", func() bool {
		select {
		case <-reached:
			return true
		default:
			return false
		}
	})
	if err := r.Link.Switch(background(t), "other"); err != nil {
		t.Fatal(err)
	}
	r.Until("the other profile", func() bool { return r.Link.Here().Profile == "other" && r.Shows("@other") })
	release()
	r.Until("the conversation in the profile it was imported in", func() bool { return held("default") })
	r.See("Imported the export")
	if held("other") {
		t.Fatal("The import went to the profile the window moved to as well.")
	}
}
