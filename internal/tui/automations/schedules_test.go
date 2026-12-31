package automations_test

import (
	"strings"
	"testing"
	"time"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// TestScheduleRunsAndShows makes a schedule, runs it, reads its answer under Runs and pauses it, all from the keyboard.
func TestScheduleRunsAndShows(t *testing.T) {
	for name, o := range looks {
		t.Run(name, func(t *testing.T) {
			model := harness.NewModel(t)
			model.On("REPORT", harness.Say{Text: long})
			o.Prepare = func(_ string, conn link.Conn) { model.Connect(t, conn) }
			r := start(t, o)
			r.See("Nothing has run on its own yet")
			r.Shot("runs-empty-" + name)
			r.Go("Schedules")
			r.See("No schedule yet")
			r.Keys("n")
			r.See("What the agent should do")
			r.Until("the field to have the keyboard", func() bool { return r.Focus() == "textbox What the agent should do" })
			r.Type("Write the REPORT")
			fill(r, "When it runs", "every day at 9am")
			r.See("9:00 AM")
			r.Shot("schedule-form-" + name)
			press(r, "Save")
			r.Gone("When it runs")
			opened(r, name, "Schedules", "Its runs")
			r.See("Write the REPORT")
			all := jobsOf(t, r.Conn)
			if len(all) != 1 || all[0].GetNextRun() == nil {
				t.Fatalf("The server has %v, not one schedule with a next run.", all)
			}
			r.See("Next run")
			r.See("in ")
			r.See(all[0].GetMeaning()[:12])
			r.Shot("schedule-" + name)

			r.Keys("r")
			r.Until("the run to end", func() bool { return len(runsOf(t, r.Conn).GetRecent()) == 1 })
			if ran := runsOf(t, r.Conn).GetRecent()[0]; ran.GetState() != "done" || ran.GetSource() != "cron" {
				t.Fatalf("The run is %v.", ran)
			}
			r.Keys("v")
			r.See("Runs of ")
			if name == "small" {
				on(r, "Runs")
				r.Keys("enter")
			}
			r.See("The report begins.")
			r.Shot("schedule-runs-" + name)
			r.Until("the dialog to close", func() bool { r.Keys("esc"); return !r.Shows("Runs of ") })

			r.Keys("p")
			r.See("until you resume it")
			r.Shot("schedule-pause-" + name)
			press(r, "Pause")
			r.See("None while it is paused")
			paused := jobsOf(t, r.Conn)[0]
			if paused.GetState() != "paused" {
				t.Fatalf("The schedule is %s after the pause.", paused.GetState())
			}
			now, err := cronv1connect.NewCronServiceClient(r.Conn).Status(background(t), &cronv1.StatusRequest{})
			if must(t, now, err).GetNext() != nil {
				t.Error("The server still names a next run for the paused schedule.")
			}
			r.Shot("schedule-paused-" + name)
			r.Keys("u")
			r.Gone("None while it is paused")
			if got := jobsOf(t, r.Conn)[0].GetState(); got != "scheduled" {
				t.Errorf("The schedule is %s after it was resumed.", got)
			}

			r.Go("Runs")
			on(r, "Runs")
			r.See("done")
			r.Shot("runs-" + name)
			if name == "small" {
				r.Keys("enter")
				r.See("Started by")
				r.Shot("run-" + name)
			}
			r.Keys("v")
			r.See("The report begins.")
			r.Keys("end")
			r.See("The report ends here.")
			r.Shot("run-output-" + name)
			r.Keys("esc")
			r.Gone("The report ends here.")
			r.Keys("o")
			r.See("The conversation " + runsOf(t, r.Conn).GetRecent()[0].GetSession())
		})
	}
}

// TestWrongTimeIsRefusedOnTheField types a time the server cannot read. Its sentence shows under the field, also after a save, and what was
// typed stays.
func TestWrongTimeIsRefusedOnTheField(t *testing.T) {
	for _, name := range []string{"wide", "small"} {
		t.Run(name, func(t *testing.T) {
			r := start(t, looks[name])
			read, err := cronv1connect.NewCronServiceClient(r.Conn).Preview(background(t), &cronv1.PreviewRequest{Schedule: "every blue moon"})
			said := must(t, read, err).GetProblem()
			if said == "" {
				t.Fatal("The server reads every blue moon as a time.")
			}
			r.Go("Schedules")
			r.See("No schedule yet")
			r.Keys("n")
			r.See("What the agent should do")
			r.Type("Look at the moon")
			fill(r, "When it runs", "every blue moon")
			r.See(strings.Join(strings.Fields(said)[:3], " "))
			press(r, "Save")
			r.Advance(time.Second)
			r.See(strings.Join(strings.Fields(said)[:3], " "))
			r.See("every blue moon")
			r.Shot("schedule-refused-" + name)
			if all := jobsOf(t, r.Conn); len(all) != 0 {
				t.Fatalf("The server took it: %v", all)
			}
			r.TabTo("textbox", "What the agent should do")
			r.See("Look at the moon")
			again(r, "When it runs", "every 2h")
			r.Gone("every blue moon")
			press(r, "Save")
			r.Until("the schedule", func() bool { return len(jobsOf(t, r.Conn)) == 1 })
		})
	}
}

// TestFailureSaysWhyAndIsSettled runs a schedule whose model fails: the run and the schedule say why, the failure is acknowledged, and the
// next run works.
func TestFailureSaysWhyAndIsSettled(t *testing.T) {
	model := harness.NewModel(t)
	model.On("BREAK", harness.Say{Fail: 400})
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		job(t, conn, &cronv1.Changes{Name: new("Breaks"), Prompt: new("BREAK"), Schedule: new("every 2h")})
	}})
	r.Go("Schedules")
	on(r, "Schedules")
	r.Keys("r")
	r.Until("the run to fail", func() bool { return jobsOf(t, r.Conn)[0].GetIncident() != nil })
	r.See("It failed once")
	r.See("scripted model")
	r.Shot("schedule-failing")
	r.Keys("i")
	r.See("Failures of Breaks")
	r.See("One run failed")
	r.Shot("schedule-failures")
	r.Keys("esc")
	r.Keys("a")
	r.Until("the failure to be acknowledged", func() bool { return jobsOf(t, r.Conn)[0].GetIncident() == nil })
	r.Go("Runs")
	on(r, "Runs")
	r.See("scripted model")
	r.See("Run it again (r)")
	r.Shot("run-failed")
	model.On("BREAK", harness.Say{Text: "It works."})
	r.Keys("r")
	r.Until("a second run", func() bool { return len(runsOf(t, r.Conn).GetRecent()) == 2 })
	r.See("done")
	r.Keys("f")
	r.See("Every run")
	r.Keys("g")
	r.See("Every 2 hours")
}

// TestNotesOfASchedule writes, renames and deletes a note.
func TestNotesOfASchedule(t *testing.T) {
	var id string
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		id = job(t, conn, &cronv1.Changes{Name: new("Keeps notes"), Prompt: new("Look"), Schedule: new("every 2h")}).GetId()
	}})
	notes := func() map[string]string {
		got, err := cronv1connect.NewCronServiceClient(r.Conn).Notes(background(t), &cronv1.JobRequest{Id: id})
		return must(t, got, err).GetNotes()
	}
	r.Go("Schedules")
	on(r, "Schedules")
	r.Keys("t")
	r.See("No notes")
	r.Keys("n")
	r.See("Write a note")
	r.Until("the field", func() bool { return r.Focus() == "textbox Name" })
	r.Type("seen")
	fill(r, "Text", "issue 7")
	press(r, "Save")
	r.Until("the note", func() bool { return notes()["seen"] == "issue 7" })
	on(r, "Notes")
	r.Shot("schedule-notes-small")
	r.Keys("e")
	r.Until("the field", func() bool { return r.Focus() == "textbox Name" })
	again(r, "Name", "reported")
	press(r, "Save")
	r.Until("the new name", func() bool { return notes()["reported"] == "issue 7" && len(notes()) == 1 })
	r.See("reported")
	r.Keys("d")
	r.See("Delete the note reported?")
	r.Keys("y")
	r.Until("the note to go", func() bool { return len(notes()) == 0 })
}

// TestIdeasBecomeSchedules takes a suggestion, dismisses another and fills in a template.
func TestIdeasBecomeSchedules(t *testing.T) {
	r := start(t, harness.Options{})
	r.Go("Schedules")
	r.See("No schedule yet")
	r.Keys("3")
	r.See("Templates")
	r.Shot("ideas-templates")
	listed := func() int {
		all, err := cronv1connect.NewCronServiceClient(r.Conn).List(background(t), &cronv1.ListRequest{})
		return len(must(t, all, err).GetSuggestions())
	}
	if listed() == 0 {
		r.Keys("l")
	}
	r.Until("suggestions", func() bool { return listed() > 1 })
	r.See("Suggested")
	on(r, "Ideas")
	r.Keys("home")
	r.Shot("ideas")
	before := listed()
	r.Keys("d")
	r.See("It is not offered again.")
	r.Keys("y")
	r.Until("the idea to go", func() bool { return listed() == before-1 })
	r.Keys("a")
	r.Until("the schedule", func() bool { return len(jobsOf(t, r.Conn)) == 1 })
	on(r, "Schedules")
	r.See("Next run")
	r.Keys("3")
	on(r, "Ideas")
	r.Keys("end")
	r.Keys("a")
	r.See("Make the schedule")
	r.Shot("idea-form")
	press(r, "Make the schedule")
	r.Until("the second schedule", func() bool { return len(jobsOf(t, r.Conn)) == 2 })
}

// TestInboxFilesResults runs a schedule that delivers to the inbox and reads the result there.
func TestInboxFilesResults(t *testing.T) {
	model := harness.NewModel(t)
	model.On("REPORT", harness.Say{Text: long})
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		made := job(t, conn, &cronv1.Changes{Name: new("Files"), Prompt: new("REPORT"), Schedule: new("every 2h"), Deliver: new("inbox")})
		done, err := cronv1connect.NewCronServiceClient(conn).Run(background(t), &cronv1.RunRequest{Id: made.GetId(), Wait: true})
		if must(t, done, err).GetOutcome() != "ok" {
			t.Fatal("The run ended with ", done)
		}
	}})
	unread := func() int32 {
		got, err := cronv1connect.NewCronServiceClient(r.Conn).Inbox(background(t), &cronv1.InboxRequest{})
		return must(t, got, err).GetUnread()
	}
	r.Go("Schedules")
	on(r, "Schedules")
	r.Keys("2")
	on(r, "Inbox")
	r.See("One is not read")
	r.See("The report begins")
	r.Shot("inbox")
	r.Keys("m")
	r.Until("it to count as read", func() bool { return unread() == 0 })
	r.See("Mark as new")
	r.Keys("m")
	r.Until("it to count as new", func() bool { return unread() == 1 })
	r.See("Mark as read")
	r.Keys("o")
	r.See("The conversation ")
	r.Until("it to count as read", func() bool { return unread() == 0 })
}

// TestSchedulerSaysHowItDoes opens the state of the scheduler and has it check now.
func TestSchedulerSaysHowItDoes(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		job(t, conn, &cronv1.Changes{Name: new("Waits"), Prompt: new("Look"), Schedule: new("every 2h")})
	}})
	r.Go("Schedules")
	on(r, "Schedules")
	r.Keys("s")
	r.See("It checks the schedules")
	r.Shot("scheduler-small")
	press(r, "Run what is due now")
	r.See("due")
	r.Keys("esc")
	on(r, "Schedules")
}

// TestScheduleIsEdited sends the results of a schedule to a file, which the server names while its path is typed, and changes nothing else.
func TestScheduleIsEdited(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		job(t, conn, &cronv1.Changes{Name: new("Report"), Prompt: new("Look"), Schedule: new("every 2h"), Limit: new(int64(600))})
	}})
	r.Go("Schedules")
	on(r, "Schedules")
	r.Keys("e")
	r.See("Change Report")
	r.TabTo("combobox", "Where the result goes")
	r.Keys("down")
	r.See("Places")
	r.Shot("schedule-places-small")
	r.Type("addresses")
	r.See("Addresses I type")
	r.Keys("enter")
	fill(r, "Addresses", "nowhere:at all")
	r.See("Unknown delivery target")
	r.Shot("schedule-place-refused-small")
	again(r, "Addresses", "file:~/day.md, notice")
	r.See("Goes to ")
	press(r, "Save")
	r.Until("the new place", func() bool { return strings.Contains(jobsOf(t, r.Conn)[0].GetDeliver(), "file:~/day.md") })
	if j := jobsOf(t, r.Conn)[0]; j.GetLimit() != 600 || j.GetSchedule() != "every 2 hours" || j.GetPrompt() != "Look" || j.GetName() != "Report" {
		t.Errorf("The save changed more than the place: %v", j)
	}
}
