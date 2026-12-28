package projects

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

func TestNoProcesses(t *testing.T) {
	w := start(t, wide)
	w.open("processes", "")
	w.see("No commands are running in the background")
	w.print("No processes")
	w.open("processes", "proc_nothing")
	w.see("does not match exactly one background command")
}

func TestProcesses(t *testing.T) {
	w := start(t, wide)
	folder := t.TempDir()
	// The model starts a command for each message that begins with "run".
	kittest.Model(t, w.env, func(a kittest.Asked) kittest.Reply {
		role, said := a.Last()
		command, ok := strings.CutPrefix(said, "run ")
		if role != "user" || !ok {
			return kittest.Reply{Text: "Started."}
		}
		args, _ := json.Marshal(map[string]any{"command": strings.TrimSpace(command), "background": true, "persist_on_release": true, "pty": strings.HasPrefix(command, "cat")})
		return kittest.Reply{Tool: "terminal", Args: string(args)}
	})
	session := ""
	run := func(command string) {
		t.Helper()
		done, err := w.env.Client.Run(context.Background(), &agentv1.RunRequest{SessionId: session, Directory: folder, Text: "run " + command},
			func(*agentv1.RunEvent) {}, icebath.FollowOptions{})
		if err != nil {
			t.Fatal(err)
		}
		session = done.GetSessionId()
	}
	run("cat")
	run("echo ready && sleep 300")
	w.chat(session, folder)
	w.open("processes", "")
	w.see("Running, takes input")
	w.see("sleep 300")
	w.print("Two processes")
	w.Resize(style.Size{W: 80, H: 24})
	w.print("Two processes in a small window")
	w.Resize(wide)

	// The command with a terminal accepts input.
	w.pick("cat  ", 40)
	w.see("Command input")
	w.write("Command input", "good morning")
	w.Press("enter")
	w.see("good morning")
	w.print("The command repeats its input")
	w.button("End input")
	w.see("End the command's input?")
	w.Press("y")
	w.see("Done")
	w.gone("Command input")
	w.print("The command has ended")
	w.Act(func() { w.env.Back() })

	// The other command shows as stopped after the user stops it, regardless of its exit status.
	w.see("sleep 300")
	w.pick("sleep 300", 60)
	w.see("ready")
	w.button("Stop")
	w.see("Stop this command?")
	w.Press("y")
	w.see("Stopped")
	w.print("Stopped")

	all, err := processService(w.env).List(context.Background(), &terminalv1.ListRequest{SessionId: session})
	if err != nil || len(all.GetProcesses()) != 2 {
		t.Fatalf("the server lists %v, %v", all, err)
	}
	w.open("processes", strings.TrimPrefix(all.GetProcesses()[0].GetId(), "proc_"))
	w.see("All processes")
	w.see("good morning")
	w.print("A process's page, opened by its ID")
	w.open("processes", "")
	w.button("Stop this session's commands")
	w.see("Stop all running commands")
	w.Press("y")
	w.see("Nothing was running")
	w.button("Show all sessions")
	w.see("every session in the profile")
}
