package automations_test

import (
	"os"
	"path/filepath"
	"testing"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// TestFailedDeliverySaysWhy has a result go to a file that cannot be written. The run shows that it did not arrive and why, and it arrives
// once the place is mended and the result is sent again.
func TestFailedDeliverySaysWhy(t *testing.T) {
	for name, o := range looks {
		t.Run(name, func(t *testing.T) {
			model := harness.NewModel(t)
			model.On("REPORT", harness.Say{Text: long})
			block := filepath.Join(t.TempDir(), "reports")
			if err := os.WriteFile(block, nil, 0o600); err != nil { // A file stands where the folder should be.
				t.Fatal(err)
			}
			o.Prepare = func(_ string, conn link.Conn) {
				model.Connect(t, conn)
				set(t, conn, "runner.delivery_tries", "1")
				made := job(t, conn, &cronv1.Changes{Name: new("Daily report"), Prompt: new("REPORT"), Schedule: new("every 2h"), Deliver: new("file:" + filepath.Join(block, "day.md"))})
				done, err := cronv1connect.NewCronServiceClient(conn).Run(background(t), &cronv1.RunRequest{Id: made.GetId(), Wait: true})
				must(t, done, err)
			}
			r := start(t, o)
			on(r, "Runs")
			r.Until("the delivery to fail", func() bool {
				all := runsOf(t, r.Conn).GetRecent()
				return len(all) == 1 && len(all[0].GetSent()) == 1 && all[0].GetSent()[0].GetResendable()
			})
			why := runsOf(t, r.Conn).GetRecent()[0].GetSent()[0].GetError()
			r.See("not delivered")
			if name == "small" {
				r.Keys("enter")
			}
			r.See("Sent to")
			r.See("failed")
			r.See("The result did not arrive. " + why[:5])
			r.Shot("delivery-failed-" + name)
			if name == "small" {
				r.Keys("esc")
			}
			r.Keys("2")
			on(r, "Deliveries")
			r.See("Did not arrive")
			r.Shot("deliveries-" + name)
			if err := os.Remove(block); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(block, 0o700); err != nil {
				t.Fatal(err)
			}
			r.Keys("s")
			r.See("then gets it twice")
			r.Keys("y")
			r.Until("the result to arrive", func() bool {
				text, _ := os.ReadFile(filepath.Join(block, "day.md"))
				return len(text) > len(long)
			})
			r.Gone("Did not arrive")
			r.See("Delivered")
			r.Keys("v")
			r.See("delivered")
			r.Gone("not delivered")
			r.Keys("3")
			on(r, "Record")
			r.See("completed")
			r.Shot("record-" + name)
		})
	}
}

// TestRunIsStopped stops a run that goes on, with a reason that its history keeps.
func TestRunIsStopped(t *testing.T) {
	model, hold := harness.NewModel(t), make(chan struct{})
	defer close(hold)
	model.On("SLOW", harness.Say{Text: "Done.", Until: hold})
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		made := job(t, conn, &cronv1.Changes{Name: new("Takes long"), Prompt: new("SLOW"), Schedule: new("every 2h")})
		done, err := cronv1connect.NewCronServiceClient(conn).Run(background(t), &cronv1.RunRequest{Id: made.GetId()})
		must(t, done, err)
	}})
	on(r, "Runs")
	r.See("One run goes on")
	r.See("running")
	r.Shot("run-going-small")
	r.Keys("x")
	r.See("Stop Takes long?")
	r.Until("the field", func() bool { return r.Focus() == "textbox Why" })
	r.Type("Not today")
	r.Shot("run-stop-small")
	press(r, "Stop the run")
	r.Until("the run to end", func() bool { return len(runsOf(t, r.Conn).GetLive()) == 0 })
	if ran := runsOf(t, r.Conn).GetRecent()[0]; ran.GetState() != "stopped" {
		t.Fatalf("The run is %s.", ran.GetState())
	}
	r.Gone("One run goes on")
	r.Keys("enter")
	r.See("Not today")
	r.Shot("run-stopped-small")
}

// TestRunIsFoundByItsConversation opens the page for a conversation, as a link from another page does.
func TestRunIsFoundByItsConversation(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		for _, name := range []string{"Older", "Newer"} {
			made := job(t, conn, &cronv1.Changes{Name: &name, Prompt: &name, Schedule: new("every 2h")})
			done, err := cronv1connect.NewCronServiceClient(conn).Run(background(t), &cronv1.RunRequest{Id: made.GetId(), Wait: true})
			must(t, done, err)
		}
	}})
	on(r, "Runs")
	all := runsOf(t, r.Conn).GetRecent()
	older := all[len(all)-1]
	found, err := runnerv1connect.NewRunnerServiceClient(r.Conn).RunOf(background(t), &runnerv1.RunOfRequest{Session: older.GetSession()})
	if !must(t, found, err).GetFound() {
		t.Fatal("The server does not know which run made the conversation.")
	}
	r.Keys("3")
	on(r, "Record")
	r.Keys("end", "v")
	r.Until("the older run to show", func() bool { return r.Shows("Older") && r.Shows("Started by") })
}

// TestHiddenCharactersShow reads an answer with a character that turns the direction of writing.
func TestHiddenCharactersShow(t *testing.T) {
	model := harness.NewModel(t)
	model.On("TRICK", harness.Say{Text: "Safe \u202egnp.exe"})
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		made := job(t, conn, &cronv1.Changes{Prompt: new("TRICK"), Schedule: new("every 2h")})
		done, err := cronv1connect.NewCronServiceClient(conn).Run(background(t), &cronv1.RunRequest{Id: made.GetId(), Wait: true})
		must(t, done, err)
	}})
	on(r, "Runs")
	r.See(`Safe \u202egnp.exe`)
}

// TestSettingsTabs opens the Settings tab of each page through a setting it has.
func TestSettingsTabs(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	for _, page := range []struct{ title, tab, shows string }{{"Runs", "4", "Parallel"}, {"Schedules", "4", "Catch up"}, {"Loops", "2", "Run limit"}, {"Webhooks", "3", "Receive"}, {"Batches", "3", "Batch size"}} {
		r.Go(page.title)
		r.Keys(page.tab)
		r.See(page.shows)
		r.Shot("settings-" + page.title)
	}
}
