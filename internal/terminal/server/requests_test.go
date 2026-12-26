//go:build !windows

package server_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"google.golang.org/protobuf/proto"

	"github.com/lotekrelay/icebath/v2/internal/config"
	"github.com/lotekrelay/icebath/v2/internal/hooks"
	"github.com/lotekrelay/icebath/v2/internal/server"
	"github.com/lotekrelay/icebath/v2/internal/terminal"
	terminalserver "github.com/lotekrelay/icebath/v2/internal/terminal/server"
	terminalv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
)

// processes returns the ProcessService client of the server of a fresh settings folder whose default profile is in use, its settings,
// and the command host it runs.
func processes(t *testing.T) (terminalv1connect.ProcessServiceClient, *config.Config, *terminal.Terminal) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv(config.ManagedDirEnv, filepath.Join(dir, "managed"))
	t.Setenv(config.ManagedSystemEnv, "")
	cfg := config.New(dir)
	if err := cfg.Load(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.ProfileDir("default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Use("default"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cfg.Close() })
	tm := terminal.New(cfg, hooks.New(cfg))
	t.Cleanup(func() { _ = tm.Close() })
	srv := server.New(cfg)
	t.Cleanup(func() { srv.Close() })
	terminalserver.Register(srv, cfg, tm)
	return terminalv1connect.NewProcessServiceClient(connect.NewClient(connectinprocess.New(srv.Services()))), cfg, tm
}

// TestKillAndStopAnswerARepeatOnce verifies that a Kill or a Stop sent again with the same request ID gets the first answer, the one that
// killed the processes, and that another request ID and none run again and are answered for processes that already ended.
func TestKillAndStopAnswerARepeatOnce(t *testing.T) {
	client, cfg, tm := processes(t)
	ctx := t.Context()
	spawn := func(session string) string {
		t.Helper()
		j, err := tm.Jobs.Spawn(ctx, terminal.Launch{Config: cfg, Session: session, Command: "sleep 30", Cwd: t.TempDir(), Env: shellHere{}})
		if err != nil {
			t.Fatal(err)
		}
		return j.ID
	}

	id := spawn("s-kill")
	killing := func(request string) (*terminalv1.KillResponse, error) {
		return client.Kill(ctx, &terminalv1.KillRequest{Id: id, RequestId: request})
	}
	first, err := killing("request-a")
	if err != nil || first.GetStatus() != "killed" {
		t.Fatalf("the first Kill = (%v, %v), want the process killed", first, err)
	}
	again, err := killing("request-a")
	if err != nil || !proto.Equal(first, again) {
		t.Errorf("Kill sent again with its request ID = (%v, %v), want the first answer %v", again, err, first)
	}
	for _, request := range []string{"request-b", ""} {
		if reply, err := killing(request); err != nil || reply.GetStatus() == "killed" {
			t.Errorf("Kill with request ID %q = (%v, %v), want it run again for a process that already ended", request, reply, err)
		}
	}

	spawn("s-stop")
	spawn("s-stop")
	stopping := func(request string) (*terminalv1.StopResponse, error) {
		return client.Stop(ctx, &terminalv1.StopRequest{SessionId: "s-stop", RequestId: request})
	}
	stopped, err := stopping("request-a")
	if err != nil || stopped.GetKilled() != 2 {
		t.Fatalf("the first Stop = (%v, %v), want both processes killed", stopped, err)
	}
	repeated, err := stopping("request-a")
	if err != nil || !proto.Equal(stopped, repeated) {
		t.Errorf("Stop sent again with its request ID = (%v, %v), want the first answer %v", repeated, err, stopped)
	}
	for _, request := range []string{"request-b", ""} {
		if reply, err := stopping(request); err != nil || reply.GetKilled() != 0 {
			t.Errorf("Stop with request ID %q = (%v, %v), want it run again and nothing left to kill", request, reply, err)
		}
	}
}

// TestInputTypesIntoAProcessThatHasATerminal verifies that Input types the user's text into a process started with a terminal, once
// for a request sent again with its request ID, that it ends the process's input when asked, and that a process without a terminal,
// one that ended, one nobody knows and a request that asks for nothing are each answered without anything typed.
func TestInputTypesIntoAProcessThatHasATerminal(t *testing.T) {
	client, cfg, tm := processes(t)
	ctx := t.Context()
	spawn := func(command string, pty bool) string {
		t.Helper()
		j, err := tm.Jobs.Spawn(ctx, terminal.Launch{Config: cfg, Session: "s-input", Command: command, Cwd: t.TempDir(), Env: shellHere{}, Pty: pty})
		if err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	listed := func(id string) *terminalv1.Process {
		t.Helper()
		reply, err := client.List(ctx, &terminalv1.ListRequest{Id: id})
		if err != nil || len(reply.GetProcesses()) != 1 {
			t.Fatalf("List of %s = (%v, %v), want the one process", id, reply, err)
		}
		return reply.GetProcesses()[0]
	}

	id := spawn(`while read line; do echo "got:$line"; done; echo over`, true)
	if !listed(id).GetInteractive() {
		t.Error("a running process started with a terminal is not listed as interactive")
	}
	line := &terminalv1.InputRequest{Id: id, Text: "hello", Enter: true, RequestId: "request-a"}
	first, err := client.Input(ctx, line)
	if err != nil || first.GetStatus() != "ok" || first.GetWritten() != int32(len("hello")+1) {
		t.Fatalf("the first Input = (%v, %v), want the line typed with its Enter", first, err)
	}
	if again, err := client.Input(ctx, line); err != nil || !proto.Equal(first, again) {
		t.Errorf("Input sent again with its request ID = (%v, %v), want the first answer %v", again, err, first)
	}
	if ended, err := client.Input(ctx, &terminalv1.InputRequest{Id: id, End: true}); err != nil || ended.GetStatus() != "ok" {
		t.Fatalf("Input that ends the input = (%v, %v), want it done", ended, err)
	}
	var wrote string
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		view, ok := tm.Jobs.Find(cfg, id)
		if ok && view.Status == "exited" {
			wrote = view.Tail
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the process did not end after its input ended, having written %q", view.Tail)
		}
	}
	// The terminal echoes what is typed, and the output of a process starts after its shell has started. A line typed while the shell
	// starts is echoed before that, so the output holds the line as typed at most once, then the line as read once.
	read := strings.Fields(wrote)
	if len(read) > 0 && read[0] == "hello" {
		read = read[1:]
	}
	if !slices.Equal(read, []string{"got:hello", "over"}) {
		t.Errorf("the process wrote %q, want the line typed at most once, read once and the loop over", wrote)
	}
	if listed(id).GetInteractive() {
		t.Error("a process that ended is still listed as interactive")
	}
	if late, err := client.Input(ctx, &terminalv1.InputRequest{Id: id, Text: "late", Enter: true}); err != nil ||
		late.GetStatus() != "already_exited" || late.GetError() == "" || late.GetWritten() != 0 {
		t.Errorf("Input to a process that ended = (%v, %v), want already_exited with a sentence and nothing typed", late, err)
	}

	plain := spawn("sleep 30", false)
	if listed(plain).GetInteractive() {
		t.Error("a process started without a terminal is listed as interactive")
	}
	if deaf, err := client.Input(ctx, &terminalv1.InputRequest{Id: plain, Text: "hello", Enter: true}); err != nil ||
		deaf.GetStatus() != "error" || deaf.GetError() == "" || deaf.GetWritten() != 0 {
		t.Errorf("Input to a process without a terminal = (%v, %v), want an error with a sentence and nothing typed", deaf, err)
	}
	if lost, err := client.Input(ctx, &terminalv1.InputRequest{Id: "proc_nobody", Text: "hello"}); err != nil || lost.GetStatus() != "not_found" {
		t.Errorf("Input to an unknown process = (%v, %v), want not_found", lost, err)
	}
	if _, err := client.Input(ctx, &terminalv1.InputRequest{Id: plain}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("Input that asks for nothing = %v, want invalid_argument", err)
	}
}
