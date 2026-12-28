package health

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	doctorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1"
	logsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the top page and keeps the pages below it hidden, like the program's shell.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	all := make([]element.Node, len(open))
	for i, p := range open {
		all[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return element.Fragment(all...)
})

// open mounts a view the same way the program opens it.
func open(t *testing.T, env *kit.Env, id, arg string, size style.Size) *utility.Harness {
	t.Helper()
	if !env.Open(id, arg) {
		t.Fatalf("there is no view %s", id)
	}
	return kittest.Mount(t, env, pages(), size)
}

// waits waits until a text shows. If the text does not appear, it logs the screen.
func waits(t *testing.T, h *utility.Harness, want string) {
	t.Helper()
	defer func() {
		if t.Failed() {
			t.Log("\n" + h.Screen().String())
		}
	}()
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, want) })
}

// leaves waits until a text disappears.
func leaves(t *testing.T, h *utility.Harness, gone string) {
	t.Helper()
	kittest.Settle(t, h, func() bool { return !kittest.Shows(h, gone) })
}

// shot logs the screen.
func shot(t *testing.T, h *utility.Harness) {
	t.Helper()
	t.Log("\n" + h.Screen().String())
}

// ready waits until an element with the given role has the focus.
func ready(t *testing.T, h *utility.Harness, role string) {
	t.Helper()
	kittest.Settle(t, h, func() bool { return len(h.Find(utility.Query{Role: role, State: style.Focused})) > 0 })
}

// press clicks the button with the given label.
func press(h *utility.Harness, label string) {
	h.Click(h.Get(utility.Query{Role: "button", Label: label}))
}

var wide, small = style.Size{W: 100, H: 30}, style.Size{W: 80, H: 24}

func TestSystem(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := open(t, env, "system", "", wide)
	waits(t, h, "Read at")
	shot(t, h)

	h.Press("v")
	waits(t, h, "Everything this computer knows")
	h.Press("down")
	h.Press("down")
	h.Press("enter")
	waits(t, h, "Detail: Full")
	waits(t, h, "Read at")
	shot(t, h)

	h.Press("h")
	waits(t, h, "Show the ends of secrets")
	waits(t, h, "Read at")

	h.Press("s")
	waits(t, h, "All sections")
	h.Press("/")
	h.Type("This computer")
	h.Press("enter")
	h.Press("enter")
	waits(t, h, "Section: This computer")
	waits(t, h, "Read at")
	shot(t, h)
	h.Resize(small)
	shot(t, h)
}

func TestSystemTextAndHealth(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := open(t, env, "system", "dump", wide)
	waits(t, h, "Paste this when you ask for help")
	kittest.Settle(t, h, func() bool { return len(h.Find(utility.Query{Role: "log"})) > 0 })
	shot(t, h)
	h.Press("h")
	waits(t, h, "Mask the keys")
	kittest.Settle(t, h, func() bool { return len(h.Find(utility.Query{Role: "log"})) > 0 })
	h.Press("w")
	waits(t, h, "File on this computer")
	press(h, "Save")
	leaves(t, h, "File on this computer")
	saved, err := filepath.Glob(filepath.Join(env.Folder, "icebath-status-*.txt"))
	if err != nil || len(saved) != 1 {
		t.Fatalf("saved %v, %v", saved, err)
	}
	if text, err := os.ReadFile(saved[0]); err != nil || len(text) == 0 {
		t.Fatalf("the saved report has %d bytes, %v", len(text), err)
	}

	h.Click(h.Get(utility.Query{Role: "tab", Label: "Live health"}))
	waits(t, h, "Used by the server")
	shot(t, h)
	h.Press("p")
	waits(t, h, "Show everything")
	leaves(t, h, "Status reports to this server's host")
}

func TestDoctor(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := open(t, env, "doctor", "offline all system settings storage", wide)
	waits(t, h, "Check again")
	waits(t, h, "Only This computer, Settings, Folders and stores")
	shot(t, h)

	h.Press("down")
	h.Press("enter")
	leaves(t, h, "Choose areas")
	shot(t, h)
	h.Act(func() { env.Back() })

	h.Click(h.Get(utility.Query{Role: "tab", Label: "Checks"}))
	waits(t, h, "Run only its area")
	shot(t, h)
	h.Press("w")
	waits(t, h, "1 check")
	shot(t, h)

	h.Press("o")
	waits(t, h, "If you do not choose any")
	waits(t, h, "Chat apps")
	shot(t, h)
	press(h, "Cancel")
	leaves(t, h, "If you do not choose any")
	h.Resize(small)
	shot(t, h)
}

func TestDoctorList(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := open(t, env, "doctor", "list cron", wide)
	waits(t, h, "Run only its area")
	waits(t, h, "Run the checks")
	waits(t, h, "cron.")
	h.Click(h.Get(utility.Query{Role: "tab", Label: "Findings"}))
	waits(t, h, "No checks have run yet")
}

func TestDoctorArgument(t *testing.T) {
	got := parseDoctor("@work fix sessions.store/index live")
	if got.profile != "work" || got.verb != "fix" || got.ref != "sessions.store/index" || got.ask.only != "sessions.store" || !got.ask.live {
		t.Errorf("parseDoctor = %+v", got)
	}
	if got := parseDoctor("cron.jobs"); got.ask.only != "cron.jobs" || !got.ask.on || got.tab != "findings" {
		t.Errorf("parseDoctor = %+v", got)
	}
}

func TestBoard(t *testing.T) {
	result := func(status doctorv1.Status) *doctorv1.Result {
		return &doctorv1.Result{Check: &doctorv1.Check{Name: "a.b", Title: "B", Area: "tools"}, Findings: []*doctorv1.Finding{
			{Status: status, Text: "found", Ref: "a.b/x", Fix: "Do it.", Repairable: true},
		}}
	}
	b := newBoard()
	old := b.begin()
	run := b.begin()
	b.result(old, result(doctorv1.Status_STATUS_FAIL))
	if n := b.store.Get().counts(); n != (counts{}) {
		t.Errorf("a replaced run counted %+v", n)
	}
	b.result(run, result(doctorv1.Status_STATUS_FAIL))
	b.summary(run, &doctorv1.Summary{Took: 5})
	if n := b.store.Get().counts(); n.failures != 1 || n.repairable != 1 || len(b.store.Get().fixes()) != 1 {
		t.Errorf("counts = %+v", n)
	}
	b.dismiss("a.b/x", true)
	if s := b.store.Get(); s.counts() != (counts{dismissed: 1}) || len(s.rows(false)) != 0 || len(s.rows(true)) != 1 {
		t.Errorf("after the dismissal: %+v", s.counts())
	}
	b.merge(result(doctorv1.Status_STATUS_GOOD))
	if n := b.store.Get().counts(); n.good != 1 || n.failures != 0 {
		t.Errorf("after the repair: %+v", n)
	}
}

func TestDebug(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := open(t, env, "debug", "", wide)
	waits(t, h, "This is the public summary")
	shot(t, h)

	h.Press("f")
	waits(t, h, "Last lines of each log")
	shot(t, h)
	press(h, "Collect")
	waits(t, h, "This is the full report")
	shot(t, h)
	h.Press("s")
	waits(t, h, "This uploads the full report")
	h.Press("n")
	leaves(t, h, "This uploads the full report")

	h.Click(h.Get(utility.Query{Role: "tab", Label: "Shared reports"}))
	waits(t, h, "No shared reports are waiting")
	h.Press("a")
	waits(t, h, "One address per line")
	press(h, "Delete")
	waits(t, h, "Enter at least one address")
	press(h, "Cancel")
	leaves(t, h, "One address per line")

	h.Click(h.Get(utility.Query{Role: "tab", Label: "Memory and CPU"}))
	kittest.Settle(t, h, func() bool {
		return kittest.Shows(h, "No memory dumps have been written") || kittest.Shows(h, "could not be loaded")
	})
	shot(t, h)
}

func TestProcess(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := open(t, env, "debug", "memory", wide)
	waits(t, h, "No memory dumps have been written")
	h.Press("m")
	waits(t, h, "Requested")
	shot(t, h)
	h.Press("v")
	waits(t, h, "Memory facts")
	h.Press("esc")
	h.Press("u")
	waits(t, h, "Duration")
	h.Press("ctrl+u")
	h.Press("ctrl+k")
	h.Type("1s")
	press(h, "Record")
	waits(t, h, "Done in")
	h.Press("esc")
	leaves(t, h, "Done in")
	waits(t, h, "CPU time used")
	shot(t, h)
}

func TestLogs(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := open(t, env, "logs", "list", wide)
	waits(t, h, "Warnings and errors")
	ready(t, h, "grid")
	shot(t, h)
	h.Press("enter")
	waits(t, h, "New records show right away")
	ready(t, h, "log")
	shot(t, h)

	h.Press("up")
	waits(t, h, "1 selected")
	h.Press("v")
	waits(t, h, "Original text")
	shot(t, h)
	h.Press("esc")
	leaves(t, h, "Original text")

	h.Press("f")
	waits(t, h, "Words to find")
	h.Type("no such words anywhere")
	press(h, "Show")
	waits(t, h, "No records match these filters")
	h.Press("x")
	waits(t, h, "New records show right away")
	h.Press("l")
	waits(t, h, "Minimum level to show")
	h.Press("esc")
	leaves(t, h, "Minimum level to show")
	h.Resize(small)
	shot(t, h)
}

func TestLogsOfOneLine(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := open(t, env, "logs", "icebath 50 --level warn", wide)
	waits(t, h, "Level: warnings and errors")
	waits(t, h, "Start with: 50")
}

func TestLogsOfNoName(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := open(t, env, "logs", "nothing-by-this-name", wide)
	waits(t, h, "nothing-by-this-name not found")
	shot(t, h)
}

func TestFeed(t *testing.T) {
	records := func(messages ...string) []*logsv1.Record {
		out := make([]*logsv1.Record, len(messages))
		for i, m := range messages {
			out[i] = &logsv1.Record{Level: "info", Message: m}
		}
		return out
	}
	f := feed{}.with(icebath.LogChange{Over: true, Read: &logsv1.ReadResponse{}, Records: records("one\nmore", "two")})
	f = f.with(icebath.LogChange{Records: records("three"), Dropped: 1})
	if len(f.records) != 2 || len(f.lines) != 2 || len(f.owners) != 2 || !strings.Contains(f.lines[0], "two") || !f.cut {
		t.Errorf("feed = %q of %d records", f.lines, len(f.records))
	}
}

func TestWriteNew(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.txt")
	if err := writeNew(path, "one"); err != nil {
		t.Fatal(err)
	}
	if err := writeNew(path, "two"); err == nil {
		t.Error("an existing file was overwritten")
	}
	if text, _ := os.ReadFile(path); string(text) != "one" {
		t.Errorf("the file has %q", text)
	}
}
