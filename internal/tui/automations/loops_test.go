package automations_test

import (
	"testing"

	loopsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1/loopsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

func loopsOf(t *testing.T, conn link.Conn) []*loopsv1.Loop {
	t.Helper()
	all, err := loopsv1connect.NewLoopsServiceClient(conn).List(background(t), &loopsv1.ListRequest{})
	return must(t, all, err).GetLoops()
}

// TestLoopStartsAndStops sets a loop on a conversation, sees its rounds, pauses, resumes, stops and removes it.
func TestLoopStartsAndStops(t *testing.T) {
	for name, o := range looks {
		t.Run(name, func(t *testing.T) {
			model := harness.NewModel(t)
			model.On("CHECK", harness.Say{Text: "The build is green."})
			o.Prepare = func(_ string, conn link.Conn) {
				model.Connect(t, conn)
				talk(t, conn, "Watch the build")
			}
			r := start(t, o)
			r.Go("Loops")
			r.See("Nothing repeats")
			r.Shot("loops-empty-" + name)
			r.Keys("n")
			r.See("Conversation")
			r.TabTo("combobox", "Conversation")
			r.Keys("down", "enter")
			fill(r, "What it sends", "CHECK the build")
			fill(r, "Every", "1h")
			r.Shot("loop-form-" + name)
			press(r, "Start it")
			r.Until("the loop", func() bool { return len(loopsOf(t, r.Conn)) == 1 })
			opened(r, name, "Loops", "Its rounds")
			r.Until("its first round", func() bool { l := loopsOf(t, r.Conn)[0]; return l.GetRuns() == 1 && !l.GetRunning() })
			r.See("What it sends")
			r.See("Next round")
			r.Shot("loop-" + name)
			r.Keys("v")
			r.See("Runs of ")
			if name == "small" {
				on(r, "Runs")
				r.Keys("enter")
			}
			r.See("The build is green.")
			r.Shot("loop-rounds-" + name)
			r.Until("the dialog to close", func() bool { r.Keys("esc"); return !r.Shows("Runs of ") })
			r.Keys("p")
			r.Until("the pause", func() bool { return loopsOf(t, r.Conn)[0].GetState() == "paused" })
			r.See("paused")
			r.Keys("u")
			r.Until("it to go on", func() bool { return loopsOf(t, r.Conn)[0].GetState() == "active" })
			r.See("Stop")
			r.Keys("x")
			r.Until("the end", func() bool { return loopsOf(t, r.Conn)[0].GetState() == "done" })
			r.See("It ended: Stopped by user.")
			r.See("Start again")
			r.Shot("loop-ended-" + name)
			r.Keys("d")
			r.See("The conversation stays.")
			r.Keys("y")
			r.Until("it to go", func() bool { return len(loopsOf(t, r.Conn)) == 0 })
			r.See("Nothing repeats")
		})
	}
}

// TestHeartbeatAndItsFolders sets a heartbeat and lets it write to a folder, which asks first.
func TestHeartbeatAndItsFolders(t *testing.T) {
	model := harness.NewModel(t)
	folder := t.TempDir()
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		talk(t, conn, "Keep me posted")
	}})
	r.Go("Loops")
	r.See("Nothing repeats")
	r.Keys("b")
	r.See("After a quiet time of")
	r.TabTo("combobox", "Conversation")
	r.Keys("down", "enter")
	fill(r, "What it sends", "Anything new?")
	fill(r, "After a quiet time of", "often")
	press(r, "Start it")
	r.See("not a valid duration")
	r.See("often")
	if len(loopsOf(t, r.Conn)) != 0 {
		t.Fatal("The server took a time it cannot read.")
	}
	r.Shot("heartbeat-refused-small")
	again(r, "After a quiet time of", "2h")
	press(r, "Start it")
	r.Until("the heartbeat", func() bool { all := loopsOf(t, r.Conn); return len(all) == 1 && all[0].GetKind() == "heartbeat" })
	opened(r, "small", "Loops", "Its rounds")
	r.Keys("f")
	r.See("One folder on each line")
	r.Until("the field", func() bool { return r.Focus() == "textbox One folder on each line" })
	r.Type(folder)
	press(r, "Save")
	r.See("Let its rounds write there?")
	r.Keys("y")
	r.Until("the folder", func() bool { w := loopsOf(t, r.Conn)[0].GetWritable(); return len(w) == 1 && w[0] == folder })
}
