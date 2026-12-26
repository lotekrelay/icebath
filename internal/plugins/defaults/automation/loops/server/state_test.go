package server

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/icebath/v2/internal/runner"
)

// Verify that loops and heartbeats migrate to the continuation session unless the continuation already has a loop or heartbeat.
func TestFollowHandsLoopsOnToTheContinuation(t *testing.T) {
	sets := map[string]*Set{"parent": {Loop: &Loop{Prompt: "loop", Status: active}, Heartbeat: &Heartbeat{Prompt: "beat", Status: active}}}
	follow(sets, "parent", "child")
	if parent, child := sets["parent"], sets["child"]; parent.Loop != nil || parent.Heartbeat != nil || child == nil || child.Loop == nil ||
		child.Loop.Prompt != "loop" || child.Heartbeat == nil || child.Heartbeat.Prompt != "beat" {
		t.Fatalf("after migration: parent=%+v, child=%+v", parent, child)
	}
	sets = map[string]*Set{"parent": {Loop: &Loop{Prompt: "old"}, Heartbeat: &Heartbeat{Prompt: "old"}},
		"child": {Loop: &Loop{Prompt: "own"}}}
	follow(sets, "parent", "child")
	if parent, child := sets["parent"], sets["child"]; parent.Loop == nil || parent.Loop.Prompt != "old" || child.Loop.Prompt != "own" ||
		parent.Heartbeat != nil || child.Heartbeat == nil || child.Heartbeat.Prompt != "old" {
		t.Fatalf("with existing child loop: child=%+v, parent=%+v", child, parent)
	}
}

// Verify that superseded marks active or paused items done while preserving an already-done reason.
func TestSupersededEndsWhatTheContinuedSessionKept(t *testing.T) {
	set := &Set{Loop: &Loop{Prompt: "old", Status: active}, Heartbeat: &Heartbeat{Prompt: "old", Status: paused}}
	superseded(set)
	if set.Loop.Status != done || set.Loop.Reason == "" || set.Heartbeat.Status != done {
		t.Fatalf("superseded set: loop=%+v heartbeat=%+v", set.Loop, set.Heartbeat)
	}
	ended := &Set{Loop: &Loop{Prompt: "old", Status: done, Reason: "The agent marked the task complete."}}
	superseded(ended)
	if ended.Loop.Reason != "The agent marked the task complete." {
		t.Fatalf("ended loop reason = %q, want preserved reason", ended.Loop.Reason)
	}
	superseded(nil)
}

// Verify that adopt migrates loops and heartbeats nearest-first while skipping sessions with active wakeups.
func TestAdoptTakesTheLoopsOfEarlierSessions(t *testing.T) {
	sets := map[string]*Set{
		"first":  {Loop: &Loop{Prompt: "first", Status: active}, Heartbeat: &Heartbeat{Prompt: "first", Status: active}},
		"second": {Loop: &Loop{Prompt: "second", Status: active}},
	}
	adopt(sets, "tip", []string{"second", "first"})
	tip, first, second := sets["tip"], sets["first"], sets["second"]
	if tip == nil || tip.Loop == nil || tip.Loop.Prompt != "second" || tip.Heartbeat == nil || tip.Heartbeat.Prompt != "first" {
		t.Fatalf("adopted tip = %+v", tip)
	}
	if second.Loop != nil || first.Heartbeat != nil || first.Loop == nil || first.Loop.Status != done {
		t.Fatalf("earlier sessions: first=%+v second=%+v", first, second)
	}
	sets = map[string]*Set{"before": {Loop: &Loop{Prompt: "running", Status: active, Awaiting: true}}}
	adopt(sets, "tip", []string{"before"})
	if before := sets["before"]; before.Loop == nil || before.Loop.Prompt != "running" || sets["tip"] != nil {
		t.Fatalf("active wakeup was migrated: before=%+v tip=%+v", before, sets["tip"])
	}
	adopt(sets, "tip", nil)
}

// Verify that ending a claimed loop or heartbeat wakeup with HaltProfile leaves it active and rewinds Fired, Count, and Last.
func TestProfileHaltRewindsClaimedWakeups(t *testing.T) {
	loops, cfg, session := loopsAt(t)
	ctx := t.Context()
	if _, err := loops.SetLoop(ctx, cfg, session, LoopSpec{Interval: time.Hour, Prompt: "check status"}); err != nil {
		t.Fatal(err)
	}
	if _, err := loops.SetHeartbeat(ctx, cfg, session, time.Hour, "check in", nil); err != nil {
		t.Fatal(err)
	}
	prior := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	now := time.Now().UTC().Truncate(time.Second)
	if err := loops.storeOf(cfg).Change(ctx, func(sets map[string]*Set) error {
		loop := sets[session].Loop
		loop.Fired, loop.Prior, loop.Last = 3, prior, now
		loop.Awaiting, loop.Claim, loop.Started = true, "loop-move", true
		beat := sets[session].Heartbeat
		beat.Count, beat.Prior, beat.Last = 2, prior, now
		beat.Awaiting, beat.Claim, beat.Started = true, "beat-move", true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	loops.ended(cfg, wake{session: session, kind: KindLoop, claim: "loop-move"},
		&runner.Run{State: runner.Stopped, Reply: runner.Reply{Halt: runner.HaltProfile}})
	loops.ended(cfg, wake{session: session, kind: KindHeartbeat, claim: "beat-move"},
		&runner.Run{State: runner.Stopped, Reply: runner.Reply{Halt: runner.HaltProfile}})
	got := stored(t, loops, cfg, session)
	if got.Loop == nil || got.Loop.Status != active || got.Loop.Fired != 2 || got.Loop.Awaiting || !got.Loop.Last.Equal(prior) {
		t.Fatalf("loop after profile halt = %+v, want active with Fired=2, Awaiting=false, Last=%v", got.Loop, prior)
	}
	if got.Heartbeat == nil || got.Heartbeat.Count != 1 || got.Heartbeat.Awaiting || !got.Heartbeat.Last.Equal(prior) {
		t.Fatalf("heartbeat after profile halt = %+v, want Count=1, Awaiting=false, Last=%v", got.Heartbeat, prior)
	}
}

// Verify that stopping a heartbeat marks it ended with actionable resume/remove commands, removing it deletes it, and every change
// (including removal) advances the timestamp reported by session controls.
func TestStopKeepsAndRemoveDeletesWhileTheChangeTimeMoves(t *testing.T) {
	loops, cfg, session := loopsAt(t)
	ctx := t.Context()
	controls := Automating(loops)
	changedAt := func() time.Time {
		t.Helper()
		_, at, err := controls.Automations(ctx, cfg, session)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	backdate := func(by time.Duration) time.Time {
		t.Helper()
		store := loops.storeOf(cfg)
		sets, err := store.Load()
		if err != nil {
			t.Fatal(err)
		}
		sets[session].Changed = sets[session].Changed.Add(-by)
		data, err := json.MarshalIndent(sets, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(store.path(), append(data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		store.files.forget(store.path())
		return changedAt()
	}
	if _, err := loops.SetHeartbeat(ctx, cfg, session, time.Hour, "check in", nil); err != nil {
		t.Fatal(err)
	}
	set := changedAt()
	if set.IsZero() {
		t.Fatal("the controls report no change time after a heartbeat was set")
	}
	set = backdate(time.Second)
	said, err := loops.Control(ctx, cfg, session, KindHeartbeat, verbStop)
	if err != nil {
		t.Fatal(err)
	}
	if beat := stored(t, loops, cfg, session).Heartbeat; beat == nil || beat.Status != done || beat.Reason != "Stopped by user." ||
		!strings.Contains(said, "/heartbeat resume") || !strings.Contains(said, "/heartbeat remove") {
		t.Fatalf("after stop: heartbeat=%+v, said=%q, want done with /heartbeat resume and /heartbeat remove guidance", beat, said)
	}
	stopped := changedAt()
	if !stopped.After(set) {
		t.Fatalf("change time after the stop = %v, want later than %v", stopped, set)
	}
	if _, err := loops.Control(ctx, cfg, session, KindHeartbeat, verbResume); err != nil {
		t.Fatal(err)
	}
	if beat := stored(t, loops, cfg, session).Heartbeat; beat == nil || beat.Status != active {
		t.Fatalf("after a resume the heartbeat is %+v, want it active again", beat)
	}
	stopped = backdate(time.Second)
	said, err = loops.Control(ctx, cfg, session, KindHeartbeat, verbRemove)
	if err != nil {
		t.Fatal(err)
	}
	if beat := stored(t, loops, cfg, session).Heartbeat; beat != nil || !strings.Contains(said, "Heartbeat removed:") {
		t.Fatalf("after removal: heartbeat=%+v, said=%q, want nil heartbeat and removal confirmation", beat, said)
	}
	kept, removed, err := controls.Automations(ctx, cfg, session)
	if err != nil || len(kept) != 0 || !removed.After(stopped) {
		t.Fatalf("controls after the removal = %v, changed %v, %v, want none, changed later than %v", kept, removed, err, stopped)
	}
}
