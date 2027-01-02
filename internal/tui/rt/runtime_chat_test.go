package rt

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

func TestRuntimeReadOnly(t *testing.T) {
	// Welcome screen (empty SessionID) is never read-only.
	if (SessionSnapshot{Mine: false}).ReadOnly() {
		t.Fatal("empty SessionID should not be read-only")
	}
	// Fixture without Transcript is writable unless WriteBar is set.
	if (SessionSnapshot{SessionID: "s1", Mine: false}).ReadOnly() {
		t.Fatal("fixture without Transcript should remain writable")
	}
	// WriteBar makes session read-only even when Mine is true.
	if !(SessionSnapshot{SessionID: "s1", Mine: true, WriteBar: sessionsv1.WriteBar_WRITE_BAR_HELD}).ReadOnly() {
		t.Fatal("session with WriteBar_HELD should be read-only")
	}
	// Active transcript with Mine=false is read-only.
	tr := &icebath.Transcript{}
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_State{State: &agentv1.State{Model: "gpt-5"}},
	})
	if !(SessionSnapshot{SessionID: "s1", Mine: false, Transcript: tr}).ReadOnly() {
		t.Fatal("transcript with Mine=false should be read-only")
	}
	if (SessionSnapshot{SessionID: "s1", Mine: true, Transcript: tr}).ReadOnly() {
		t.Fatal("transcript with Mine=true and no WriteBar should be writable")
	}
}

func TestRuntimeShellDeepClone(t *testing.T) {
	r := NewOffline()
	defer r.Close()

	r.mu.Lock()
	r.shell.Live = []*agentv1.LiveSession{{SessionId: "s1", Busy: true}}
	r.shell.Roster = []*agentv1.RosterSession{{SessionId: "s1", Subagents: 2}}
	r.shell.Changes = map[string]uint64{"cron": 3}
	r.publishShellLocked()
	r.mu.Unlock()

	snap := r.ShellStore.Get()
	if len(snap.Live) != 1 || len(snap.Roster) != 1 || snap.Changes["cron"] != 3 {
		t.Fatalf("unexpected snap: live=%d roster=%d changes=%v", len(snap.Live), len(snap.Roster), snap.Changes)
	}
	// Mutating the published snapshot must not mutate internal state.
	snap.Live[0] = &agentv1.LiveSession{SessionId: "mutated"}
	snap.Roster[0] = &agentv1.RosterSession{SessionId: "mutated"}
	snap.Changes["cron"] = 99

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.shell.Live[0].GetSessionId() != "s1" {
		t.Fatalf("Live was not cloned: %s", r.shell.Live[0].GetSessionId())
	}
	if r.shell.Roster[0].GetSessionId() != "s1" {
		t.Fatalf("Roster was not cloned: %s", r.shell.Roster[0].GetSessionId())
	}
	if r.shell.Changes["cron"] != 3 {
		t.Fatalf("Changes was not cloned: %v", r.shell.Changes)
	}
}

func TestRuntimeErrorInfoSessionReason(t *testing.T) {
	detail, err := connectproto.NewErrorDetail(&sessionsv1.Refusal{
		Reason:    "session_busy",
		SessionId: "sess-42",
	})
	if err != nil {
		t.Fatal(err)
	}
	cerr := connect.NewError(connect.CodeFailedPrecondition, "session busy").WithDetail(detail)
	info := DescribeError(cerr)
	if info.SessionReason != "session_busy" {
		t.Fatalf("SessionReason = %q, want session_busy", info.SessionReason)
	}
	if info.SessionID != "sess-42" {
		t.Fatalf("SessionID = %q, want sess-42", info.SessionID)
	}
}

func TestRuntimeSendClearsErrorTextAndOfflineVersion(t *testing.T) {
	r := NewOffline()
	defer r.Close()

	if got := r.ShellStore.Get().Version; got != "" {
		t.Fatalf("offline default Version = %q, want empty", got)
	}
	r.mu.Lock()
	r.session.ErrorText = "previous error"
	r.publishSessionLocked()
	r.mu.Unlock()

	_ = r.Send(context.Background(), "hello")
	if got := r.SessionStore.Get().ErrorText; got == "previous error" {
		t.Fatalf("stale ErrorText was not cleared on Send")
	}

	r.mu.Lock()
	before := r.sessLimit
	r.mu.Unlock()
	r.LoadMoreSessions()
	r.mu.Lock()
	after := r.sessLimit
	r.mu.Unlock()
	if after <= before {
		t.Fatalf("sessLimit did not increase: before=%d after=%d", before, after)
	}
}
