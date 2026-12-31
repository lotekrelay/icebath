package system_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	debugv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/debug/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/debug/v1/debugv1connect"
	diagnosticsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/diagnostics/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/diagnostics/v1/diagnosticsv1connect"
	doctorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1/doctorv1connect"
	monitoringv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/monitoring/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/monitoring/v1/monitoringv1connect"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1/pausev1connect"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui2/system"
)

func TestMain(m *testing.M) { harness.Main(m) }

func start(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = []shell.Place{system.Place()}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// finding returns the finding of a check whose text is text, as the server gives it now.
func finding(t *testing.T, conn link.Conn, check, text string) *doctorv1.Finding {
	t.Helper()
	stream, err := doctorv1connect.NewDoctorServiceClient(conn).Run(background(t), &doctorv1.RunRequest{Only: []string{check}, Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var found *doctorv1.Finding
	for {
		message, err := stream.Receive()
		if err == io.EOF {
			return found
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range message.GetResult().GetFindings() {
			if f.GetText() == text {
				found = f
			}
		}
	}
}

func set(t *testing.T, conn link.Conn, key, value string) {
	t.Helper()
	if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: key, Value: value, Consented: true}); err != nil {
		t.Fatal(err)
	}
}

func setting(t *testing.T, conn link.Conn, key string) string {
	t.Helper()
	got, err := configv1connect.NewConfigServiceClient(conn).Get(background(t), &configv1.GetRequest{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetSetting().GetValue()
}

// checked waits until the checks that run as the page opens are over.
func checked(r *harness.Rig) {
	r.Until("the checks to end", func() bool { return r.Shows(" in order  ") && !r.Shows("Checking ") })
}

// pick filters the list to one row, and leaves the focus on the list.
func pick(r *harness.Rig, words string) {
	r.Keys("/")
	r.Type(words)
	r.Keys("enter")
	r.Until("the row "+words, func() bool { return r.Shows(words) })
}

const missing = "SOUL.md is missing"

func TestHealthRepairsAFinding(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r := start(t, o)
			checked(r)
			if at := r.Focus(); at != "listbox Findings and facts" {
				t.Fatalf("The findings should have the focus, not %s.", at)
			}
			r.Shot("health-" + name)
			before := finding(t, r.Conn, "profile", missing)
			if before == nil || !before.GetRepairable() {
				t.Fatalf("The server no longer finds what this test repairs: %v", before)
			}
			pick(r, missing)
			if name == "small" {
				r.Keys("enter")
				r.See("Health / SOUL.md")
				r.Shot("health-small-detail")
			}
			r.Keys("p")
			r.Until("the repair", func() bool { return finding(t, r.Conn, "profile", missing) == nil })
			if _, err := os.Stat(filepath.Join(r.Dir, "SOUL.md")); err != nil {
				found, _ := filepath.Glob(filepath.Join(r.Dir, "*", "*", "SOUL.md"))
				if len(found) == 0 {
					t.Fatal("The repair made no SOUL.md: ", err)
				}
			}
			r.Gone("! " + missing)
		})
	}
}

func TestHealthDismissesAndRestores(t *testing.T) {
	r := start(t, harness.Options{})
	checked(r)
	pick(r, missing)
	r.Keys("d")
	r.Until("the dismissal", func() bool { return finding(t, r.Conn, "profile", missing).GetDismissed() })
	r.Gone("! " + missing)
	r.Keys("g")
	r.See("Dismissed")
	r.See("Restore")
	r.Keys("d")
	r.Until("the finding to count again", func() bool { return !finding(t, r.Conn, "profile", missing).GetDismissed() })
}

func TestHealthAsksBeforeWhatCostsMoneyOrChangesMuch(t *testing.T) {
	r := start(t, harness.Options{})
	checked(r)
	r.Keys("l")
	r.See("They make real requests")
	r.Keys("esc")
	r.Gone("They make real requests")
	r.Keys("shift+r")
	r.See("Repair everything that can be repaired?")
	r.See(missing)
	r.Shot("health-repair-all")
	r.Keys("n")
	r.Gone("Repair everything that can")
	if finding(t, r.Conn, "profile", missing) == nil {
		t.Fatal("It was repaired although the person said no.")
	}
	r.Keys("r")
	r.See("Checking")
	r.Keys("x")
	r.See("Stopped.")
}

func TestHealthReportIsCopied(t *testing.T) {
	r := start(t, harness.Options{})
	checked(r)
	r.Keys("y")
	r.See("on the clipboard")
	text, err := r.Terminal().ReadClipboard()
	if err != nil || !strings.Contains(text, "icebath") {
		t.Fatalf("The clipboard holds %q: %v", text, err)
	}
}

func TestProcessWritesProfiles(t *testing.T) {
	r := start(t, harness.Options{})
	checked(r)
	r.Keys("2")
	r.See("Memory profiles")
	r.See("Used by the server")
	r.Keys("m")
	dumps := func() int {
		listed, err := diagnosticsv1connect.NewDiagnosticsServiceClient(r.Conn).Dumps(background(t), &diagnosticsv1.DumpsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return len(listed.GetDumps())
	}
	r.Until("a memory profile", func() bool { return dumps() == 1 })
	r.See("asked for")
	r.TabTo("spinbutton", "Seconds")
	r.Keys("end", "backspace", "backspace")
	r.Type("1")
	r.TabTo("button", "Record CPU use")
	r.Keys("enter")
	r.See("Recording for 1 second")
	r.See("of CPU time in")
	r.Shot("process-wide")
}

// pastes is a paste server on loopback, which the setting debug.address names so a report never leaves this computer.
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
		name := fmt.Sprintf("/paste-%d", len(p.kept)+1)
		p.kept[name] = string(body)
		fmt.Fprint(w, "http://"+r.Host+name)
	case http.MethodDelete:
		delete(p.kept, r.URL.Path)
	}
}

func (p *pastes) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.kept)
}

func TestSupportReportIsSharedAndTakenBack(t *testing.T) {
	store := &pastes{kept: map[string]string{}}
	web := httptest.NewServer(store)
	t.Cleanup(web.Close)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { set(t, conn, "debug.address", web.URL+"/") }})
	checked(r)
	r.Keys("3")
	r.See("Nothing leaves this computer until you share it.")
	r.See("Nothing you shared is online.")
	r.Keys("a")
	r.See("Share it")
	r.Shot("support-wide")
	if store.count() != 0 {
		t.Fatal("Collecting a report uploaded it.")
	}
	r.Keys("s")
	r.See("Put this report online?")
	r.Shot("support-question")
	r.Keys("n")
	r.Gone("Put this report online?")
	if store.count() != 0 {
		t.Fatal("The report went online although the person said no.")
	}
	r.Keys("s")
	r.See("Put this report online?")
	r.Keys("y")
	r.See("The report is online.")
	if store.count() == 0 {
		t.Fatal("Nothing was uploaded.")
	}
	pending, err := debugv1connect.NewDebugServiceClient(r.Conn).Pending(background(t), &debugv1.PendingRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(pending.GetLinks()) > 0 {
		r.TabTo("button", "Take it offline")
		r.Keys("enter")
		r.Until("the paste to go", func() bool { return store.count() == 0 })
		r.See("Nothing you shared is online.")
	} else {
		t.Fatal("The server does not list what was shared.")
	}
}

func TestLogsFilterTheWholeLog(t *testing.T) {
	r := start(t, harness.Options{})
	r.Go("Logs")
	r.See("following")
	r.Until("the records to have the focus", func() bool { return r.Focus() == "log Records" })
	r.See(" I runner")
	r.Shot("logs-wide")

	r.Keys("l")
	r.See("warn and above")
	r.Keys("down", "down", "down", "enter")
	r.Gone(" I runner")
	r.See(" W ")
	r.Keys("a")
	r.See(" I runner")

	r.Keys("/")
	r.Type("no such words anywhere")
	r.See("No record fits")
	r.Shot("logs-none")
	r.Keys("esc")
	r.See(" I runner")

	// A record opens whole and narrows the log to its component.
	if at := r.Focus(); at != "log Records" {
		r.TabTo("log", "Records")
	}
	r.Keys("home", "down", "enter")
	r.See("Written by")
	r.Shot("logs-record")
	r.Keys("c")
	r.Gone("Written by")
	r.Keys("a")

	// Held, the page keeps still and counts what comes.
	r.See(" I runner")
	r.Keys("p")
	r.See("held, ") // A record can come in the same moment.
	pauses := pausev1connect.NewPauseServiceClient(r.Conn)
	for range 3 {
		if _, err := pauses.Pause(background(t), &pausev1.PauseRequest{Everything: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := pauses.Unpause(background(t), &pausev1.UnpauseRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	set(t, r.Conn, "debug.lines", "123")
	set(t, r.Conn, "monitoring.export.enabled", "true")
	set(t, r.Conn, "monitoring.export.enabled", "false")
	r.Until("new records to wait", func() bool { return r.Shows("new record") && !r.Shows("held, 0 new") })
	r.Keys("p")
	r.See("following")
	r.Until("the records to have the focus", func() bool { return r.Focus() == "log Records" })
}

// TestLogsKeepTheirFilter opens the page on one log, narrows it, and comes back to it. What the page was opened for is not applied again.
func TestLogsKeepTheirFilter(t *testing.T) {
	var nav shell.Nav
	aside := component.View(func(c *state.Ctx) element.Node {
		nav = state.Use(c, shell.Current)
		return component.Text("Something else")
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{
		{ID: "aside", Title: "Aside", Letter: "a", Pages: []shell.Page{{ID: "aside", Title: "Aside", View: func(shell.Visit) element.Node { return aside() }}}},
		system.Place()}})
	r.See("Something else")
	r.Act(func() { nav.Open("logs", "errors") })
	r.See("Any level")
	r.Until("the page to have the keyboard", func() bool { return r.Focus() != "nothing" })
	r.Keys("l")
	r.See("warn and above")
	r.Keys("down", "down", "down", "enter")
	r.Gone("Any level")
	r.Go("Aside")
	r.See("Something else")
	r.Keys("esc")
	r.See("Records")
	r.Advance(500 * time.Millisecond)
	if r.Shows("Any level") {
		t.Fatalf("The filter is gone after coming back:\n%s", r.Text())
	}
}

func TestExportsTurnTestAndTell(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { set(t, conn, "monitoring.export.endpoint", "http://127.0.0.1:9") }})
	r.Go("Logs")
	r.Keys("2")
	r.See("What leaves this computer")
	r.Shot("exports-wide")
	overview, err := monitoringv1connect.NewMonitoringServiceClient(r.Conn).Overview(background(t), &monitoringv1.OverviewRequest{})
	if err != nil {
		t.Fatal(err)
	}
	first := overview.GetExports()[0]
	if first.GetEnabled() || first.GetScrape() != nil {
		t.Fatalf("The first export is not the collector, turned off: %v", first)
	}
	// The test of an export nobody listens for fails, and says so.
	r.Keys("e")
	r.See("Send a test failed")
	r.Shot("exports-failed")
	r.Keys("enter")
	r.See("Turn on " + first.GetTitle())
	r.Keys("y")
	r.Until("the export to be on", func() bool { return setting(t, r.Conn, first.GetSetting()) == "true" })
	r.See("Turn off")
	if at := r.Focus(); at != "listbox Exports" {
		t.Fatalf("The list should have the focus again, not %s.", at)
	}

	at := slices.IndexFunc(overview.GetExports(), func(e *monitoringv1.Export) bool { return e.GetScrape() != nil })
	for range at {
		r.Keys("down")
	}
	r.See("Show the token")
	r.Keys("t")
	token, err := monitoringv1connect.NewMonitoringServiceClient(r.Conn).Token(background(t), &monitoringv1.TokenRequest{})
	if err != nil {
		t.Fatal(err)
	}
	r.See(token.GetToken()[:20])

	r.Keys("3")
	r.See("Filter Metrics")
	r.Shot("metrics-wide")
	r.Keys("4")
	r.Until("the events", func() bool { return r.Shows("Filter Events") || r.Shows("No events") })
	r.Shot("events-wide")
}

func TestEveryControlByKeyboardAtTheSmallestSize(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	checked(r)
	want := func(stops []string, controls ...string) {
		t.Helper()
		for _, control := range controls {
			if !slices.Contains(stops, control) {
				t.Errorf("Tab never reaches the %s. It stops at: %s", control, strings.Join(stops, " > "))
			}
		}
	}
	want(r.Reach(), "button Check again", "button Check the network too", "button Show what is in order", "listbox Findings and facts", "tab Checks and facts")
	r.Keys("2")
	r.See("Memory profiles")
	want(r.Reach(), "spinbutton Seconds", "button Write a memory profile", "button Record CPU use", "tab Server process")
	r.Shot("process-small")
	r.Keys("3")
	r.See("Collect a report")
	want(r.Reach(), "checkbox With setup details and logs", "button Collect a report", "tab Support reports")
	r.Shot("support-small")

	r.Go("Logs")
	r.See("following")
	stops := r.Reach()
	want(stops, "log Records", "tab Records", "textbox")
	if fields := len(slices.DeleteFunc(slices.Clone(stops), func(s string) bool { return s != "combobox" })); fields != 5 {
		t.Errorf("Tab reaches %d of the 5 filters.", fields)
	}
	r.Shot("logs-small")
	r.Keys("2")
	r.See("Filter Exports")
	r.Shot("exports-small")
	r.Keys("enter")
	r.See("What leaves this computer")
	want(r.Reach(), "button Turn on", "button Send a test", "button Send what is queued")
	r.Shot("exports-small-detail")
	r.Keys("esc")
	r.See("Filter Exports")
	r.Keys("3")
	r.See("Filter Metrics")
	r.Keys("4")
	r.Until("the events", func() bool { return r.Shows("Filter Events") || r.Shows("No events") })
	r.Shot("events-small")
}

func TestLight(t *testing.T) {
	r := start(t, harness.Options{Light: true})
	checked(r)
	r.Shot("health-light")
	r.Keys("2")
	r.See("Memory profiles")
	r.Shot("process-light")
	r.Go("Logs")
	r.See("following")
	r.Shot("logs-light")
	r.Keys("2")
	r.See("What leaves this computer")
	r.Shot("exports-light")
	r.Keys("ctrl+k")
	r.Type("log")
	r.See("Pages")
	r.Shot("palette-light")
}

func TestSizes(t *testing.T) {
	r := start(t, harness.Options{Size: style.Size{W: 200, H: 60}})
	checked(r)
	r.Shot("health-200")
	r.Resize(style.Size{W: 104, H: 30})
	r.Advance(200 * time.Millisecond)
	r.Shot("health-104")
	r.Resize(harness.Small)
	r.Advance(200 * time.Millisecond)
	if !r.Shows("Findings and facts") || r.Shows("Logs") {
		t.Fatalf("The small window does not show the page alone:\n%s", r.Text())
	}
	r.Keys("ctrl+o")
	r.See("Logs")
	r.Until("the drawer to stop", func() bool {
		return r.Shows("System               s") || r.Shows("System                s") || r.Focus() == "tree Places"
	})
	r.Advance(time.Second)
	r.Shot("rail-80")
}
