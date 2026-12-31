package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	doctorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1/doctorv1connect"
	logsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1/logsv1connect"
	remotev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1/remotev1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
)

// system opens the window on a page of System as a browser of the terminal, with the arrival panel closed.
func system(t *testing.T, o options, path string) *rig {
	t.Helper()
	page, _, _ := strings.Cut(path, "?")
	o.Launch = url.Values{"to": {page}}
	r := open(t, o)
	r.Until("the page", onSystem(`document.querySelector('.sys')`))
	r.Press("Escape")
	r.Visit(path)
	return r
}

// focused waits until the focus is on something whose name or text holds words.
func (r *rig) focused(words string) {
	r.t.Helper()
	r.Until("the focus on "+words, `((document.activeElement.getAttribute('aria-label') ?? '') + ' ' + document.activeElement.innerText).includes(`+quoted(words)+`)`)
}

// onto presses Tab until the name of what has the focus holds words.
func (r *rig) onto(words string) {
	r.t.Helper()
	var seen []string
	for range 80 {
		now := r.Focused()
		if strings.Contains(now, words) {
			return
		}
		seen = append(seen, now)
		r.Press("Tab")
	}
	r.t.Fatalf("Tab never came to something with %q. It went over %q", words, seen)
}

// row puts the focus on the row of the list that holds words, with the filter of the page.
func (r *rig) row(words string) {
	r.t.Helper()
	r.Press("/")
	r.Clear()
	r.Type(words)
	r.Until("the row "+words, onSystem(`document.querySelectorAll('[data-rows] .srv').length > 0`)+` && `+onSystem(`document.querySelector('.srv')`)+`.innerText.toLowerCase().includes(`+quoted(strings.ToLower(words))+`)`)
	r.Press("Tab")
	r.onto(words)
}

// asked waits for the question an action asks, and checks that an Enter nobody meant changes nothing: the focus is on Cancel.
func (r *rig) asked(title string) {
	r.t.Helper()
	r.Until("the question "+title, `[...document.querySelectorAll('[role=dialog]')].at(-1)?.innerText.includes(`+quoted(title)+`)`)
	r.Until("the focus on Cancel", `document.activeElement.innerText.trim() === 'Cancel'`)
}

// agree presses the button beside Cancel in the question that shows.
func (r *rig) agree() {
	r.t.Helper()
	r.Press("Shift+Tab", "Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
}

const missingSoul = "SOUL.md is missing"

// doctorFinds runs one check of the doctor on the server and returns what it found with a text, nil for nothing.
func doctorFinds(r *rig, check, text string) *doctorv1.Finding {
	r.t.Helper()
	stream, err := doctorv1connect.NewDoctorServiceClient(r.Conn).Run(r.t.Context(), &doctorv1.RunRequest{Only: []string{check}, Offline: true})
	if err != nil {
		r.t.Fatal(err)
	}
	defer stream.Close()
	var found *doctorv1.Finding
	for {
		m, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return found
		}
		if err != nil {
			r.t.Fatal(err)
		}
		for _, f := range m.GetResult().GetFindings() {
			if f.GetText() == text {
				found = f
			}
		}
	}
}

// TestSystemFixesAFinding goes from a failing check to its fix, applies it after the question, and sees the check pass.
func TestSystemFixesAFinding(t *testing.T) {
	r := system(t, options{}, "health")
	r.Until("the checks to end", onSystem(`document.querySelector('.sys-verdict .muted')?.innerText.startsWith('Checked')`))
	r.Until("the focus on the finding that shows", `document.activeElement.matches('.srv[aria-current=true]')`)
	if f := doctorFinds(r, "profile", missingSoul); f == nil || !f.GetRepairable() {
		t.Fatalf("The server no longer finds what this test repairs: %v", f)
	}
	r.row("SOUL.md")
	r.See("What fixes it, and icebath can do it")
	r.depict("health-fix")
	r.Press("Enter")
	r.asked("Let icebath fix this?")
	r.depict("health-fix-question")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if doctorFinds(r, "profile", missingSoul) == nil {
		t.Fatal("It was fixed although nobody agreed.")
	}
	r.focused("SOUL.md")
	r.Press("p")
	r.asked("Let icebath fix this?")
	r.agree()
	r.Eventually("the profile in order", func() bool { return doctorFinds(r, "profile", missingSoul) == nil })
	r.Until("the finding to leave the list", `!`+onSystem(`document.querySelector('.split')`)+`?.innerText.includes(`+quoted(missingSoul)+`)`)
	r.depict("health-fixed")

	// A finding set aside no longer counts, and comes back.
	r.Press("/")
	r.Clear()
	r.Visit("health?show=attention")
	r.Until("another finding", onSystem(`document.querySelector('.srv')`))
	r.Press("Tab")
	r.focused("")
	var before int
	count := onSystem(`document.querySelectorAll('.srv').length`)
	r.Eval(count, &before)
	r.Eval(onSystem(`document.querySelector('.srv').focus()`), nil)
	r.Press("d")
	r.Until("one finding less", count+` === `+itoa(before-1)+` || `+onSystem(`document.querySelector('.seg')`)+`.innerText.includes('Set aside1') || `+onSystem(`document.querySelector('.seg')`)+`.innerText.includes('Set aside 1')`)
}

func itoa(n int) string { data, _ := json.Marshal(n); return string(data) }

// systemLogFile returns the path of icebath's own log of the profile.
func systemLogFile(r *rig) string {
	r.t.Helper()
	for _, f := range ask(r, logsv1connect.NewLogsServiceClient(r.Conn).Files, &logsv1.FilesRequest{}).GetFiles() {
		if f.GetName() == "icebath" {
			return f.GetPaths()[len(f.GetPaths())-1]
		}
	}
	r.t.Fatal("The server lists no log of its own.")
	return ""
}

// sysLog appends records to the server's own log, as one of its parts does.
func sysLog(r *rig, messages ...string) {
	r.t.Helper()
	path := systemLogFile(r)
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		r.t.Fatal(err)
	}
	defer f.Close()
	for _, m := range messages {
		line, _ := json.Marshal(map[string]any{"level": "warn", "time": time.Now().Format(time.RFC3339Nano), "caller": "internal/pier/watch.go:12", "message": m, "ship": "Aurora"})
		if _, err := f.Write(append(line, '\n')); err != nil {
			r.t.Fatal(err)
		}
	}
}

// sysDownloads has the browser save files into a folder of the test, and returns it.
func sysDownloads(r *rig) string {
	r.t.Helper()
	dir := filepath.Join(filepath.Dir(r.Dir), "downloads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		r.t.Fatal(err)
	}
	r.must(r.b.call(r.session, "Page.setDownloadBehavior", map[string]any{"behavior": "allow", "downloadPath": dir}, nil))
	return dir
}

// savedFile waits for a file that the browser downloaded, by the end of its name, and returns its path.
func savedFile(r *rig, dir, end string) string {
	r.t.Helper()
	found := ""
	r.Eventually("a download that ends in "+end, func() bool {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), end) {
				found = filepath.Join(dir, e.Name())
			}
		}
		return found != ""
	})
	return found
}

// TestSystemLogs follows the log live while a filter is typed, reads one record in full without losing the place, and exports.
func TestSystemLogs(t *testing.T) {
	r := system(t, options{Prepare: func(r *rig) {
		var old []string
		for i := range 120 {
			old = append(old, "An older record "+itoa(i))
		}
		sysLog(r, old...)
	}}, "logs")
	dir := sysDownloads(r)
	r.See("An older record 119")
	r.Until("the focus in the search", `document.activeElement.getAttribute('aria-label') === 'Words in the records'`)
	r.Until("the end to be followed", onSystem(`document.querySelector('.sys-foot')`)+`.innerText.includes('following')`)
	r.Type("harbour")
	r.See("No record fits this filter")
	r.Until("the follow of the filter", onSystem(`document.querySelector('.sys-foot')`)+`.innerText.includes('following')`)
	sysLog(r, "harbour light seen", "nothing of note", "harbour master said \x1b[31mstop\u202e now")
	r.See("harbour light seen")
	r.See("harbour master said")
	if r.Shows("nothing of note") {
		t.Fatal("A record that does not fit the filter came through it.")
	}
	r.Until("the focus and the text to stay in the search", `document.activeElement.value === 'harbour'`)
	// Going on typing narrows it, and what comes meanwhile is held to the new words.
	r.Type(" light")
	r.Gone("harbour master said")
	sysLog(r, "harbour light gone", "harbour bell")
	r.See("harbour light gone")
	r.Until("the words to stay", `document.activeElement.value === 'harbour light'`)
	r.depict("logs-filtered")

	// A record in full, its hidden characters written out.
	r.Clear()
	r.Type("harbour master")
	r.See("harbour master said")
	r.Press("ArrowDown")
	r.focused("harbour master said")
	r.Press("Enter")
	r.See("internal/pier/watch.go:12")
	r.Until("the escapes", `document.activeElement.innerText.includes('\\x1b[31mstop\\u202e now') && document.activeElement.innerText.includes('Aurora')`)
	r.depict("logs-record")
	r.Press("Escape")
	r.Gone("internal/pier/watch.go:12")

	// Reading earlier records, the page stays where it is while new ones come, and says how many.
	r.Press("/")
	r.Clear()
	r.See("An older record 119")
	r.Until("the end to be followed", onSystem(`document.querySelector('.sys-foot')`)+`.innerText.includes('following')`)
	r.Press("ArrowDown")
	r.Until("a row", `document.activeElement.classList.contains('sys-log')`)
	r.Press("Home")
	r.See("you are reading earlier records")
	var top float64
	r.Eval(onSystem(`document.querySelector('.sys-logs')`)+`.scrollTop`, &top)
	sysLog(r, "a late record", "another late record")
	r.See("2 new")
	r.Until("the place to stay", onSystem(`document.querySelector('.sys-logs')`)+`.scrollTop === `+itoa(int(top)))
	r.depict("logs-earlier")
	r.Press("End")
	r.See("another late record")

	// What the filter shows goes into a file.
	r.Press("/")
	r.Type("harbour")
	r.Gone("another late record")
	r.Until("the follow of the filter", onSystem(`document.querySelector('.sys-foot')`)+`.innerText.includes('following')`)
	r.Press("Tab")
	r.Press("ArrowDown")
	r.Reach("Export")
	r.Press("Enter")
	r.See("with the words harbour")
	r.depict("logs-export")
	r.Press("Enter")
	r.See("records are in icebath-icebath-")
	data, err := os.ReadFile(savedFile(r, dir, ".log"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 4 || !strings.Contains(string(data), "harbour bell") || strings.Contains(string(data), "late record") {
		t.Fatalf("The export has %d lines:\n%s", len(lines), data)
	}
}

func serviceOf(r *rig, title string) *runnerv1.Service {
	r.t.Helper()
	for _, s := range ask(r, runnerv1connect.NewRunnerServiceClient(r.Conn).Services, &runnerv1.ServicesRequest{}).GetServices() {
		if s.GetTitle() == title && !s.GetElsewhere() {
			return s
		}
	}
	r.t.Fatalf("The server lists no service %s.", title)
	return nil
}

// memoryTrim is a service that only gives memory back, so stopping it touches nothing.
const memoryTrim = "Memory trim"

// TestSystemServices restarts, stops and starts a service, and stops a process the agent started.
func TestSystemServices(t *testing.T) {
	m := newModel(t)
	var chat string
	r := system(t, options{Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		chat = runInBackground(r, m, "Watch the build", agentRuns{text: "echo ready; cat", pty: true}, agentRuns{text: "i=0; while true; do i=$((i+1)); echo built $i targets; sleep 0.3; done"})
	}}, "services")
	r.row(memoryTrim)
	r.depict("services")
	starts := serviceOf(r, memoryTrim).GetStarts()
	r.Press("r")
	r.asked("Restart Memory trim?")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if serviceOf(r, memoryTrim).GetStarts() != starts {
		t.Fatal("A stray Enter restarted the service.")
	}
	r.Press("r")
	r.asked("Restart Memory trim?")
	r.depict("service-question")
	r.agree()
	r.Eventually("another start", func() bool { s := serviceOf(r, memoryTrim); return s.GetUp() && s.GetStarts() > starts })
	r.See("will restart once stopped")
	r.focused(memoryTrim)
	r.Press("x")
	r.asked("Stop Memory trim?")
	r.agree()
	r.Eventually("the service stopped", func() bool { s := serviceOf(r, memoryTrim); return s.GetHeld() && !s.GetUp() })
	r.Until("the word for it", onSystem(`document.querySelector('.srv')`)+`.innerText.includes('stopped')`)
	r.depict("service-stopped")
	r.Until("a way to start it", onSystem(`document.querySelector('.d')`)+`.innerText.includes('Start')`)
	r.Press("u")
	r.Eventually("the service started", func() bool { return serviceOf(r, memoryTrim).GetUp() })

	r.Visit("services?tab=processes")
	r.row("echo ready")
	r.See("ready")
	r.Reach("Type into the process")
	r.Type("hello there")
	r.Press("Enter")
	r.Until("the echo", onSystem(`document.querySelector('.sys-out pre')`)+`.innerText.includes('hello there')`)
	r.Until("an empty field with the focus", `document.activeElement.value === '' && document.activeElement.getAttribute('aria-label') === 'Type into the process'`)
	r.depict("process")
	r.ReachBack("Filter the processes")
	r.row("built")
	r.Until("its output", onSystem(`document.querySelector('.sys-out pre')`)+`?.innerText.includes('built 2 targets')`)
	r.See("Watch the build")
	alive := func() int {
		n := 0
		for _, p := range processesOf(r, chat) {
			if p.GetStatus() == "running" {
				n++
			}
		}
		return n
	}
	r.Press("Enter")
	r.asked("Stop this process?")
	r.depict("process-question")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if alive() != 2 {
		t.Fatal("A stray Enter stopped a process.")
	}
	r.Press("x")
	r.asked("Stop this process?")
	r.agree()
	r.Eventually("one process less", func() bool { return alive() == 1 })
	r.See("It is stopped.")
	r.Until("the word for it", onSystem(`document.querySelector('.srv')`)+`.innerText.includes('stopped')`)
	r.depict("process-stopped")
}

// TestSystemCleanUp says what a clean-up removes, removes exactly that, and leaves the rest.
func TestSystemCleanUp(t *testing.T) {
	var paths map[string]string
	r := system(t, options{Prepare: func(r *rig) {
		setSystem(r, "disk_cleanup.enabled", "true")
		paths = noteFiles(r, map[string]string{"test_parser.py": "test", "test_lexer.py": "test", "notes-research.md": "research"})
	}}, "storage?tab=files")
	r.See("test_parser.py")
	r.See("notes-research.md")
	r.depict("files")
	there := func(name string) bool { _, err := os.Stat(paths[name]); return err == nil }
	question := cleanupOf(r).GetQuestion()
	r.Press("u")
	r.asked(question)
	r.Until("what goes, and nothing else", `(() => { const said = [...document.querySelectorAll('[role=dialog]')].at(-1).innerText; return said.includes('test_parser.py') && said.includes('test_lexer.py') && !said.includes('notes-research.md') })()`)
	r.depict("files-question")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if !there("test_parser.py") {
		t.Fatal("A stray Enter deleted a file.")
	}
	r.Press("u")
	r.asked(question)
	r.agree()
	r.Eventually("the due files gone", func() bool { return !there("test_parser.py") && !there("test_lexer.py") })
	r.See("Deleted 2 paths")
	if !there("notes-research.md") {
		t.Fatal("A file that was not due went too.")
	}
	r.depict("files-done")

	// One file by its own question.
	r.onto("notes-research.md")
	r.Press("Delete")
	r.asked("Delete ")
	r.agree()
	r.Eventually("the file gone", func() bool { return !there("notes-research.md") })
	r.See("No temporary file is noted")

	// The form keeps what was typed when the server refuses, says why on the field, and takes a path that is allowed.
	kept := filepath.Join(filepath.Dir(r.Dir), "scratch", "table.csv")
	writeFile(t, kept, "a,b\n")
	r.Press("n")
	r.Type("/etc/hostname")
	r.Press("Enter")
	r.Until("the refusal on the field", `document.activeElement.getAttribute('aria-invalid') === 'true' && document.activeElement.value === '/etc/hostname'`)
	r.depict("files-refused")
	r.Clear()
	r.Type(kept)
	r.Press("Tab")
	r.Type("research")
	r.Press("Enter")
	r.Eventually("the file noted", func() bool { return len(cleanupOf(r).GetItems()) == 1 })
	r.Until("the form to close", `!document.querySelector('.scrim')`)
	r.See("table.csv")
	r.onto("table.csv")
	r.Press("f")
	r.Eventually("the file left alone", func() bool { return len(cleanupOf(r).GetItems()) == 0 })
	if _, err := os.Stat(kept); err != nil {
		t.Fatal("Leaving it alone deleted it: ", err)
	}
}

// signedIn lists the browsers of the web client.
func signedIn(r *rig) []*webappv1.Browser {
	r.t.Helper()
	return ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Get, &webappv1.GetRequest{}).GetBrowsers()
}

// byPassword opens a second browser that signs in with the server's password.
func byPassword(r *rig, path string) *tab {
	r.t.Helper()
	turnOn(r)
	other := newTab(r.t)
	other.Size(1440, 900)
	other.Go("http://" + r.Address + "/webapp/" + path)
	other.Until("the door", `document.activeElement?.id === 'door-password'`)
	other.Type(password(r))
	other.Press("Enter")
	other.Until("the page", `document.querySelector('.app .page:not([hidden]) .sys')`)
	return other
}

// TestSystemSignsABrowserOut signs a second browser out by its name after the question. An Enter on its row signs nobody out.
func TestSystemSignsABrowserOut(t *testing.T) {
	r := system(t, options{}, "connection?tab=web")
	other := byPassword(r, "connection")
	other.Allow("401", "4401", "WebSocket", "socket")
	r.Until("both browsers", onSystem(`document.querySelectorAll('.grid tbody tr[data-row]').length === 2`))
	r.depict("browsers")
	r.onto("Chrome on Linux")
	r.Press("Home")
	r.Until("the row of the other browser", `document.activeElement.matches('tr[data-row]') && !document.activeElement.innerText.includes('this one')`)
	r.Press("Enter")
	r.Press("Enter")
	if n := len(signedIn(r)); n != 2 || r.Has(".scrim") {
		t.Fatalf("An Enter on the row did something: %d browsers are signed in.", n)
	}
	r.Press("Delete")
	r.asked("Sign out Chrome on Linux?")
	r.Until("which one it is", `[...document.querySelectorAll('[role=dialog]')].at(-1).innerText.includes('127.0.0.1')`)
	r.depict("browser-question")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if len(signedIn(r)) != 2 {
		t.Fatal("A stray Enter signed a browser out.")
	}
	r.Press("Delete")
	r.asked("Sign out Chrome on Linux?")
	r.agree()
	r.Eventually("one browser", func() bool {
		all := signedIn(r)
		return len(all) == 1 && all[0].GetSignIn() == webappv1.SignIn_SIGN_IN_LINK
	})
	r.See("Chrome on Linux is signed out.")
	other.Until("the door in the other browser", `document.getElementById('door-password')`)

	// Everyone at once asks too, and names each.
	r.Press("X")
	r.asked("Sign every browser out?")
	r.Press("Escape")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if len(signedIn(r)) != 1 {
		t.Fatal("Escape signed a browser out.")
	}
	// Turning the web client off says that this browser goes too, and does nothing until it is agreed to.
	r.Reach("Keep the web client on")
	r.Press("Space")
	r.asked("Turn the web client off?")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if got := ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Get, &webappv1.GetRequest{}).GetState(); got != webappv1.State_STATE_ON {
		t.Fatalf("A stray Enter changed the web client: %v", got)
	}
}

// pastes is a paste service on loopback, so a report never leaves this computer.
type pastes struct {
	mu   sync.Mutex
	kept map[string]string
}

func (p *pastes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch r.Method {
	case http.MethodPost:
		body, _ := io.ReadAll(r.Body)
		name := "/paste-" + itoa(len(p.kept)+1)
		p.kept[name] = string(body)
		_, _ = io.WriteString(w, "http://"+r.Host+name)
	case http.MethodDelete:
		delete(p.kept, r.URL.Path)
	}
}

func (p *pastes) all() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, text := range p.kept {
		out = append(out, text)
	}
	return out
}

// TestSystemSharesAReport shows everything a report holds before anything leaves, sends it after the question, and takes it back.
func TestSystemSharesAReport(t *testing.T) {
	store := &pastes{kept: map[string]string{}}
	web := httptest.NewServer(store)
	t.Cleanup(web.Close)
	r := system(t, options{Prepare: func(r *rig) { setSystem(r, "debug.address", web.URL+"/") }}, "health?tab=support")
	r.See("No report of yours is online")
	r.Press("m")
	r.See("What it holds, all of it")
	var shown string
	r.Eval(onSystem(`document.querySelector('.sys-text pre')`)+`.textContent`, &shown)
	r.depict("support")
	if len(store.all()) != 0 || len(shown) < 100 {
		t.Fatalf("Making the report sent %d pastes, and the page shows %d characters.", len(store.all()), len(shown))
	}
	r.Press("s")
	r.asked("Send this report?")
	r.depict("support-question")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if len(store.all()) != 0 {
		t.Fatal("A stray Enter sent the report.")
	}
	r.Press("s")
	r.asked("Send this report?")
	r.agree()
	r.See("The report is online.")
	if all := store.all(); len(all) == 0 || !slices.ContainsFunc(all, func(text string) bool { return strings.Contains(text, strings.TrimSpace(shown[:80])) }) {
		t.Fatalf("What was sent is not what was shown: %q", store.all())
	}
	r.depict("support-shared")
	r.Reach("Delete")
	r.Press("Enter")
	r.asked("Delete this paste?")
	r.agree()
	r.Eventually("nothing online", func() bool { return len(store.all()) == 0 })
	r.See("No report of yours is online")
}

// TestSystemAnotherServer checks and refuses another server for the clients of the profile on the field it concerns, and asks before it is used.
func TestSystemAnotherServer(t *testing.T) {
	r := system(t, options{}, "connection?tab=saved")
	saved := func() string {
		return ask(r, remotev1connect.NewRemoteServiceClient(r.Conn).Get, &remotev1.GetRequest{}).GetShown()
	}
	r.Reach("Address or connection link")
	r.Type("http://127.0.0.1:1")
	r.Reach("Check it first")
	r.Press("Enter")
	r.Within(time.Minute, "why it does not answer", onSystem(`document.querySelector('.in.bad')`))
	r.depict("saved-refused")
	r.ReachBack("Address or connection link")
	r.Press("Enter")
	r.asked("Use that server?")
	r.depict("saved-question")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if at := saved(); at != "" {
		t.Fatalf("A stray Enter saved %s.", at)
	}
	r.Until("what was typed to stay", `[...`+onSystem(`document.querySelectorAll('input')`)+`].some(e => e.value === 'http://127.0.0.1:1')`)
	// Without a password the server refuses it, and the form keeps what was typed.
	r.Allow("400", "412")
	r.ReachBack("Address or connection link")
	r.Press("Enter")
	r.asked("Use that server?")
	r.agree()
	r.See("Give the password for the server at")
	r.Until("what was typed to stay", `[...`+onSystem(`document.querySelectorAll('input')`)+`].some(e => e.value === 'http://127.0.0.1:1')`)
	r.depict("saved-needs-password")
	r.Reach("Password")
	r.Type("not-a-real-password")
	r.Press("Enter")
	r.asked("Use that server?")
	r.agree()
	r.Eventually("the other server saved", func() bool { return saved() == "http://127.0.0.1:1" })
	r.See("Use this server again")
	r.Reach("Use this server again")
	r.Press("Enter")
	r.asked("Go back to this server?")
	r.agree()
	r.Eventually("this server again", func() bool { return saved() == "" })
}
