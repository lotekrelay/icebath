package fleet

import (
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// TestGather puts together what the server tells in several places: a subagent of the fan-out whose start only the list knows, one that
// waits for its turn, one that goes on later, and background tasks that failed, in the fan-out and outside of it.
func TestGather(t *testing.T) {
	at := timestamppb.New(time.Now().Add(-time.Minute))
	all := gather([]*agentv1.Subagent{
		{Id: "a", Goal: "Survey", Status: "running", Started: timestamppb.New(time.Time{})},
		{Id: "b", ParentId: "a", Goal: "Count", Status: "queued"},
		{Id: "c", Goal: "Fetch", Status: "failed"},
		{Id: "d", DelegationId: "one", TaskIndex: 1, Goal: "Build", Status: "completed"},
	}, &agentv1.SubagentsResponse{
		Subagents: []*agentv1.LiveSubagent{{Id: "a", Goal: "Survey", Status: "running", Started: at}, {Id: "e", ParentId: "a", Goal: "Older", Status: "running", Started: at}},
		Waiting:   []*agentv1.WaitingSubagent{{Id: "c", Goal: "Fetch", Note: "waiting to resume at 5 PM"}},
		Failed: []*agentv1.FailedDelegation{{DelegationId: "one", TaskIndex: 1, Status: "error", Error: "It was lost."},
			{DelegationId: "two", Status: "error", Goal: "Deploy", Error: "The server ended.", Dispatched: at, Completed: timestamppb.New(at.AsTime().Add(10 * time.Second))}},
	})
	by := map[string]*agent{}
	for _, a := range all {
		by[a.name()] = a
	}
	if len(all) != 6 || len(by) != 6 {
		t.Fatalf("There are %d subagents.", len(all))
	}
	for name, want := range map[string]struct {
		mark  ui.State
		word  string
		doing string
	}{"Survey": {ui.Working, "running", ""}, "Count": {ui.Off, "queued", ""}, "Older": {ui.Working, "running", ""}, "Fetch": {ui.Attention, "waits to go on", "Waiting to resume at 5 PM"},
		"Build": {ui.Good, "done", "It was lost."}, "Deploy": {ui.Failed, "failed", "The server ended."}} {
		if mark, word := by[name].mark(); mark != want.mark || word != want.word || by[name].doing() != want.doing {
			t.Errorf("%s is %q and does %q.", name, word, by[name].doing())
		}
	}
	if took := by["Survey"].took(); took < 50*time.Second || took > time.Hour {
		t.Errorf("The one without a start in the fan-out took %s.", took)
	}
	if took := by["Deploy"].took(); took != 10*time.Second {
		t.Errorf("The task that failed took %s.", took)
	}
	top := grown(all)
	if top[0].name() != "Survey" || len(top[0].below) != 2 || top[1].name() != "Fetch" {
		t.Errorf("The tree starts with %s and %s.", top[0].name(), top[1].name())
	}
	if found := matching(all, "count QUEUED"); len(found) != 2 {
		t.Errorf("The filter shows %d, not the one it finds under the one that started it.", len(found))
	}
}

// TestStopped says what stopping did for every answer of the server, the one for a subagent that ended a moment before included.
func TestStopped(t *testing.T) {
	for _, done := range []*agentv1.InterruptResponse{{Found: true, Outcome: "interrupt_requested"}, {Outcome: "dismissed"}, {Outcome: "stop_recorded"}} {
		if out := stopped(done); !out.OK() || out.Said == "" {
			t.Errorf("%v shows as %v.", done, out)
		}
	}
	if out := stopped(&agentv1.InterruptResponse{}); out.OK() || out.Said == "" {
		t.Errorf("A subagent that ended already shows as %v.", out)
	}
}

// TestWritten shows each answer to a request for a transcript. The server answers with the whole of it or none at present, so one that was
// cut comes from here.
func TestWritten(t *testing.T) {
	worker := func(status string) *agent {
		return &agent{Subagent: &agentv1.Subagent{Id: "a", Goal: "Survey", Status: status}}
	}
	for want, p := range map[string]struct {
		status string
		answer *agentv1.TailResponse
	}{
		"This is the end of the transcript.": {"completed", &agentv1.TailResponse{Available: true, Truncated: true, Text: "The last line."}},
		"It has written nothing yet.":        {"running", &agentv1.TailResponse{Running: true}},
		"It left no transcript.":             {"completed", &agentv1.TailResponse{}},
		"Its transcript is not kept":         {"completed", &agentv1.TailResponse{ChildSessionId: "b"}},
	} {
		h := utility.Render(t, written(tailProps{agent: worker(p.status)}, p.answer), &utility.Options{Options: app.Options{Size: style.Size{W: 80, H: 24}}})
		h.ExpectText(want)
		if p.answer.GetAvailable() {
			h.ExpectText(p.answer.GetText())
		}
		h.Unmount()
	}
}

// TestStartNotKnown has the server give the zero time as the start, as it saves a subagent that waited for its turn. Neither the reply nor
// the subagent shows a duration then, and one with a start does.
func TestStartNotKnown(t *testing.T) {
	end := time.Now()
	for _, start := range []*timestamppb.Timestamp{nil, {}, timestamppb.New(time.Time{})} {
		if _, known := moment(start); known {
			t.Errorf("%v counts as a start.", start)
		}
		if took := lasted(&agentv1.SpawnTree{Started: start, Finished: timestamppb.New(end)}); took != 0 {
			t.Errorf("A reply that started at %v lasted %s.", start, took)
		}
		if took := (&agent{Subagent: &agentv1.Subagent{Status: "running", Started: start}}).took(); took != 0 {
			t.Errorf("A subagent that started at %v took %s.", start, took)
		}
	}
	if took := lasted(&agentv1.SpawnTree{Started: timestamppb.New(end.Add(-time.Minute)), Finished: timestamppb.New(end)}); took != time.Minute {
		t.Errorf("A reply of a minute lasted %s.", took)
	}
}
