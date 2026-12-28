package hooks

import (
	"context"
	"testing"

	loopsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// chat creates a session and shows it in the chat.
func chat(t *testing.T, env *kit.Env, title string) string {
	t.Helper()
	made, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Create(context.Background(),
		&sessionsv1.CreateRequest{Title: title, Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	id := made.GetSession().GetId()
	env.SetSession(kit.Session{ID: id, Title: title})
	return id
}

func TestLoop(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, nil)
	w := open(t, env, "loop", "", wide)
	w.see("This chat has no session yet")
	w.print()
	w.Unmount()

	id := chat(t, env, "Garden plans")
	w = open(t, env, "loop", "", wide)
	w.see("Start the loop")
	w.print()
	w.write("Prompt", "Water the plants.")
	w.write("Every", "2h")
	w.flip("Wait first")
	w.Press("ctrl+s")
	w.see("Garden plans")
	w.see("every 2 hours")
	w.print()

	w.press("Pause")
	w.see("Paused")
	w.press("Resume")
	w.see("Active")

	// Changing its folders does not start it over.
	folder := t.TempDir()
	w.press("Folders")
	w.see("The schedule and the number of runs stay")
	w.write("May write to", folder)
	w.print()
	w.Press("ctrl+s")
	w.see("Limit")
	answer, err := (desk{env: env}).loops().Status(context.Background(), &loopsv1.LoopRequest{Session: id, Kind: kindLoop})
	if err != nil || len(answer.GetLoops()) != 1 || len(answer.GetLoops()[0].GetWritable()) != 1 {
		t.Fatalf("the loop is %v, %v", answer, err)
	}

	w.press("Edit")
	w.see("Saving starts it over")
	w.write("Number of runs", "4")
	w.print()
	w.Press("ctrl+s")
	w.see("It ends after 4 runs.")
	w.press("Stop")
	w.see("A run in progress is cancelled")
	w.Press("y")
	w.see("Ended")
	w.press("Remove")
	w.see("Remove it from")
	w.Press("y")
	w.see("Start the loop")
}

func TestHeartbeat(t *testing.T) {
	env := kittest.Start(t, Views()...)
	chat(t, env, "Garden plans")
	w := open(t, env, "heartbeat", "every 10 minutes check the weather", wide)
	w.see("check the weather")
	w.print()
	w.Press("ctrl+s")
	w.see("of inactivity")
	w.Unmount()

	w = open(t, env, "heartbeat", "writable", wide)
	w.see("The schedule and the number of runs stay")
	w.Unmount()

	for _, size := range []style.Size{wide, {W: 80, H: 24}} {
		w = open(t, env, "loops", "", size)
		w.see("Garden plans")
		w.print()
		w.Unmount()
	}
	w = open(t, env, "loops", "", wide)
	w.see("Garden plans")
	w.press("Pause")
	w.see("Paused")
	w.press("Reload")
	w.press("Edit")
	w.see("How long the chat has to be idle")
	w.press("Cancel")
	w.see("Prompts that wake a session")
	w.press("Stop")
	w.see("A run in progress is cancelled")
	w.Press("y")
	w.see("Run again")
	w.press("Remove")
	w.Press("y")
	w.see("No session has a loop")
}

func TestParseLoop(t *testing.T) {
	for _, each := range []struct {
		kind, arg, mode string
		start           loopDraft
	}{
		{kindLoop, "", modeShow, loopDraft{}},
		{kindLoop, "status", modeShow, loopDraft{}},
		{kindLoop, "writable", modeFolders, loopDraft{}},
		{kindLoop, "keep fixing the tests", modeEdit, loopDraft{Prompt: "keep fixing the tests"}},
		{kindLoop, "every 1.5h sum up --times 3 --later --until it is empty", modeEdit,
			loopDraft{Every: "1.5h", Prompt: "sum up", Times: "3", Later: true, Until: "it is empty"}},
		{kindHeartbeat, "every 2 hours read the inbox", modeEdit, loopDraft{Every: "2 hours", Prompt: "read the inbox"}},
	} {
		if mode, start := parseLoop(each.kind, each.arg); mode != each.mode || start != each.start {
			t.Errorf("parseLoop(%q) = %q, %+v", each.arg, mode, start)
		}
	}
	for seconds, want := range map[float64]string{0: "", 90: "1m30s", 7200: "2h", 5400: "1h30m", 600: "10m"} {
		if got := intervalText(seconds); got != want {
			t.Errorf("intervalText(%v) = %q, want %q", seconds, got, want)
		}
	}
}
