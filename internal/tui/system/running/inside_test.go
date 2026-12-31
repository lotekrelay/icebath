package running

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// host answers for processes that no client can have a server start: one outside any chat, and one that cannot be stopped.
type host struct {
	terminalv1connect.UnimplementedProcessServiceHandler
	stops []string
	kills []string
}

func (h *host) Stop(_ context.Context, r *terminalv1.StopRequest) (*terminalv1.StopResponse, error) {
	h.stops = append(h.stops, r.GetSessionId())
	return &terminalv1.StopResponse{Killed: 1}, nil
}

func (h *host) Kill(_ context.Context, r *terminalv1.KillRequest) (*terminalv1.KillResponse, error) {
	h.kills = append(h.kills, r.GetId())
	switch r.GetId() {
	case "stuck":
		return &terminalv1.KillResponse{Status: "error", Error: "The system refused the signal."}, nil
	case "alone":
		return &terminalv1.KillResponse{Status: "killed"}, nil
	}
	return &terminalv1.KillResponse{Status: "already_exited"}, nil
}

// TestStopNamesWhatStillRuns stops processes of two chats and one outside any chat, one of which cannot be stopped.
func TestStopNamesWhatStillRuns(t *testing.T) {
	h, server := &host{}, connect.NewServer()
	terminalv1connect.RegisterProcessServiceHandler(server, h)
	some := []process{}
	for _, p := range []*terminalv1.Process{{Id: "one", SessionId: "a"}, {Id: "stuck", SessionId: "a", Command: "stubborn"}, {Id: "two", SessionId: "b"}, {Id: "alone"}} {
		some = append(some, process{Process: p})
	}
	told := 0
	out, err := stop(t.Context(), connect.NewClient(connectinprocess.New(server)), lang.English(), some, func(n int) { told = n })
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.stops, []string{"a", "b"}) || !slices.Equal(h.kills, []string{"one", "stuck", "two", "alone"}) {
		t.Errorf("It stopped the chats %q and asked for the processes %q.", h.stops, h.kills)
	}
	if out.Tone != link.Warned || !strings.Contains(out.Said, "Stopped 3 processes.") || out.Detail != "stubborn: The system refused the signal." || told != 3 {
		t.Errorf("It says %q after it counted %d.", out.Text(), told)
	}
}

func TestServicesStandByWhatTheyNeed(t *testing.T) {
	at := timestamppb.New(time.Now().Add(-time.Hour))
	well := &runnerv1.Service{Name: "well", Title: "Well", Pid: 1, Wanted: true, Up: true, Ready: true, Since: at, Health: "well", Verbs: []string{"restart", "down", "once"}}
	gone := &runnerv1.Service{Name: "gone", Title: "Gone", Pid: 1, Wanted: true, Gone: "The token is refused.", Unwell: "Stopped until restarted. The token is refused.",
		Since: at, Health: "failed", Said: "Stopped permanently", Starts: 4, Deaths: 3, Failing: 2,
		Last: &runnerv1.End{At: at, Ran: durationpb.New(2 * time.Second), Kind: "failed", Cause: "401 Unauthorized."}}
	crashed := &runnerv1.Service{Name: "crashed", Title: "Crashed", Pid: 1, Wanted: true, Unwell: "Crashed.", Since: at, Health: "unwell", Next: timestamppb.New(time.Now().Add(30 * time.Second))}
	moving := &runnerv1.Service{Name: "moving", Title: "Moving", Pid: 1, Wanted: true, Up: true, Stopping: true, Since: at, Health: "unwell", Said: "Restarting"}
	late := &runnerv1.Service{Name: "late", Title: "Late", Pid: 1, Stopping: true, Late: true, Up: true, Since: at, Health: "failed"}
	held := &runnerv1.Service{Name: "held", Title: "Held", Pid: 1, Held: true, Since: at, Health: "stopped", Said: "Stopped by user"}
	proxy := []*runnerv1.Unit{{Name: "proxy", Title: "Proxy", Profile: "work", State: "failed", Unwell: "The port is taken."}}
	far := &runnerv1.Service{Name: "far", Title: "Far", Pid: 77, Elsewhere: true, Wanted: true, Up: true, Ready: true, Since: at, Health: "well", Units: []*runnerv1.Unit{
		{Name: "own", Title: "Own", State: "running"}, {Name: "shared", Title: "Shared", State: "running"}}}
	near := &runnerv1.Service{Name: "far", Title: "Far", Pid: 1, Wanted: true, Up: true, Ready: true, Since: at, Health: "well", Units: []*runnerv1.Unit{{Name: "shared", Title: "Shared", State: "running"}}}
	well.Units = proxy
	words := lang.English()
	var got []string
	for _, e := range entriesOf([]*runnerv1.Service{well, near, far, gone, crashed, moving, late, held}) {
		o := e.order("restart")
		got = append(got, e.group()+": "+e.name()+": "+map[bool]string{true: "77", false: "0"}[o.pid == 77]+": "+e.row(words).Status)
	}
	want := []string{
		"Needs attention: Proxy: 0: failed",
		"Needs attention: Gone: 0: Stopped permanently",
		"Needs attention: Crashed: 0: Starts again in 29 seconds",
		"Needs attention: Late: 0: Stopping for 1 hour, past its limit",
		"On the way: Moving: 0: Restarting",
		"Working: Well: 0: up",
		"Working: Far: 0: up",
		"Working: Shared: 0: running",
		"Working: Far: 77: up",
		"Working: Own: 77: running",
		"Stopped: Held: 0: Stopped by user",
	}
	if !slices.Equal(got, want) {
		t.Errorf("The services stand as\n%s\nand not as\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	var facts []string
	for _, f := range (entry{service: gone}).facts(words) {
		facts = append(facts, f.Label+": "+f.Value+" "+strings.Join(f.Notes, " "))
	}
	all := strings.Join(facts, "\n")
	for _, fact := range []string{"Problem: Stopped until restarted. The token is refused.", "Crashes: 3 in 4 starts The last 2 runs ended within ten seconds each.",
		"Last end: 401 Unauthorized. ", "after it ran for 2 seconds"} {
		if !strings.Contains(all, fact) {
			t.Errorf("The facts lack %q:\n%s", fact, all)
		}
	}
}

func TestHowAProcessEnded(t *testing.T) {
	words := lang.English()
	for want, p := range map[string]*terminalv1.Process{
		"stopped":       {Status: "exited", CompletionReason: "killed", HasExitCode: true, ExitCode: -15},
		"exit code 3":   {Status: "exited", CompletionReason: "exited", HasExitCode: true, ExitCode: 3},
		"ended":         {Status: "exited", CompletionReason: "exited", HasExitCode: true},
		"lost":          {Status: "exited", CompletionReason: "lost"},
		"did not start": {Status: "exited", CompletionReason: "failed_start", HasExitCode: true, ExitCode: 127},
	} {
		if row := (process{Process: p}).row(words); row.Status != want || row.State == ui.Good {
			t.Errorf("A process that %s reads %q.", want, row.Status)
		}
	}
	names := chatsOf([]process{{Process: &terminalv1.Process{SessionId: "s1"}}, {Process: &terminalv1.Process{SessionId: "s2"}}, {Process: &terminalv1.Process{SessionId: "s3"}}, {Process: &terminalv1.Process{}}},
		map[string]string{"s1": "Dev", "s2": "Dev"})
	if names["s1"] != "Dev" || names["s2"] != "Dev (s2)" || names["s3"] != "s3" || names[""] != outside {
		t.Errorf("The chats are called %v.", names)
	}
}

func TestTape(t *testing.T) {
	var before tape
	now := before.add(icebath.ProcessOutput{Text: "one\r\n10%\r50%\r100%\r\nready> "})
	if got := now.lines(); !slices.Equal(got, []string{"one", "100%", "ready> "}) {
		t.Errorf("The tape shows %q.", got)
	}
	next := now.add(icebath.ProcessOutput{Text: "yes\x07\ntwo"})
	if got := next.lines(); !slices.Equal(got, []string{"one", "100%", "ready> yes", "two"}) {
		t.Errorf("The tape shows %q.", got)
	}
	if got := now.lines(); got[2] != "ready> " {
		t.Errorf("A tape that was handed over changed to %q.", got)
	}
	if got := next.add(icebath.ProcessOutput{Text: "later\n", Truncated: true}); !got.cut || !slices.Equal(got.lines(), []string{"later"}) {
		t.Errorf("After a gap the tape shows %q.", got.lines())
	}
	if got := next.add(icebath.ProcessOutput{Text: "again\n", Over: true}); got.cut || !slices.Equal(got.lines(), []string{"again"}) {
		t.Errorf("After a new start the tape shows %q.", got.lines())
	}
	long := next.add(icebath.ProcessOutput{Text: strings.Repeat("line\n", linesMost+1)})
	if !long.cut || len(long.lines()) > linesMost {
		t.Errorf("The tape holds %d lines.", len(long.lines()))
	}
}

// TestProcessesKeepTheirPlace ends a process, starts another in its chat, and starts one in a chat of its own.
func TestProcessesKeepTheirPlace(t *testing.T) {
	at := func(all []process) string {
		var ids []string
		for _, p := range all {
			ids = append(ids, p.GetId())
		}
		return strings.Join(ids, " ")
	}
	now := time.Now()
	old := &terminalv1.Process{Id: "old", SessionId: "b", Status: "exited", SinceExitSeconds: 60}
	first := &terminalv1.Process{Id: "first", SessionId: "a", Status: "running", UptimeSeconds: 50}
	second := &terminalv1.Process{Id: "second", SessionId: "a", Status: "running", UptimeSeconds: 40}
	all := arrange(nil, []*terminalv1.Process{old, second, first}, now)
	if got := at(all); got != "first second old" {
		t.Errorf("At first the order is %s.", got)
	}
	ended := &terminalv1.Process{Id: "first", SessionId: "a", Status: "exited", UptimeSeconds: 55}
	third, other := &terminalv1.Process{Id: "third", SessionId: "a", Status: "running"}, &terminalv1.Process{Id: "other", SessionId: "c", Status: "running"}
	all = arrange(all, []*terminalv1.Process{old, ended, second, third, other}, now.Add(5*time.Second))
	if got := at(all); got != "first second third old other" {
		t.Errorf("Later the order is %s.", got)
	}
	if age := all[1].age().Round(time.Second); age < 40*time.Second {
		t.Errorf("The start of a process moved, so it runs for %s.", age)
	}
}
