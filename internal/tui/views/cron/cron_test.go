package cron

import (
	"context"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the most recently opened page, like the program.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("No page is open.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client with the cron view open.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

// open mounts the view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, arg string, size style.Size) window {
	t.Helper()
	env.Open("cron", arg)
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// see waits until the text is on the screen and advances the view's clock while it waits.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until the text is not on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 400 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// closed waits until no dialog is open. While a dialog is open, the page's keys do nothing, so a test waits for the dialog to close
// before it presses a page key.
func (w window) closed() {
	w.t.Helper()
	for range 400 {
		if len(w.Find(utility.Query{Role: "dialog"})) == 0 {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("a dialog stayed open\n%s", w.Screen().String())
}

// print logs the screen.
func (w window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// press clicks the last button with the label. If a dialog is open, that is the dialog's button. It first waits for the toasts to
// disappear, because they could cover the button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// tab opens the tab with the label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types text into the field with the label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
	w.Type(text)
}

// made saves a job directly through the server.
func made(t *testing.T, env *kit.Env, name string) *cronv1.Job {
	t.Helper()
	prompt, schedule, paused := "Say what is new.", "every 2h", true
	answer, err := service(env).Save(context.Background(), &cronv1.SaveRequest{
		Changes: &cronv1.Changes{Name: &name, Prompt: &prompt, Schedule: &schedule, Paused: &paused},
	})
	if err != nil {
		t.Fatal(err)
	}
	return answer.GetJob()
}

var wide = style.Size{W: 110, H: 34}

func TestJob(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "", wide)
	w.see("There are no scheduled jobs")
	w.print()

	// The new job starts with an invalid schedule.
	w.Press("a")
	w.see("The next runs show here")
	w.write("Name", "Morning news")
	w.write("Prompt", "Read the news and say what matters.")
	w.write("Schedule", "every banana")
	w.see("not a valid")
	for range len("banana") {
		w.Press("backspace")
	}
	w.Type("2h")
	w.see("Means")
	w.print()
	w.tab("Rules")
	w.write("Longest run", "soon")
	w.Press("ctrl+s")
	w.see("enter a duration")
	for range len("soon") {
		w.Press("backspace")
	}
	w.Type("30m")
	w.print()
	w.tab("Model")
	w.print()
	w.tab("Context")
	w.see("Once you have other jobs")
	w.print()
	w.tab("Script")
	w.print()
	w.tab("Access")
	w.print()
	w.tab("Delivery")
	w.print()
	w.Press("ctrl+s")
	w.see("Overview")
	w.see("30 minutes")
	w.print()

	// The job is paused and resumed.
	w.Press("p")
	w.see("Paused by you")
	w.Press("p")
	w.gone("Paused by you")
	w.Press("t")
	w.see("the job stays paused")
	w.write("Until", "3h")
	w.write("Reason", "On holiday")
	w.press("Pause")
	w.gone("the job stays paused")
	w.see("On holiday")
	w.print()

	// The job gets a new name and another delivery address.
	w.Press("e")
	w.see("Cancel")
	w.write("Name", " again")
	w.tab("Delivery")
	w.Advance(20 * time.Second) // Wait for the toasts at the top right to disappear before clicking there
	w.Click(w.Find(utility.Query{Role: "button", Label: "Choose"})[0])
	w.see("Every home chat")
	w.print()
	w.Press("tab")
	w.Type("nowhere")
	w.gone("Every home chat")
	// The first Enter moves from the search field to the list, and the second Enter chooses the option.
	w.Press("down")
	w.Press("enter")
	w.Press("enter")
	w.see("notice, local")
	w.Press("ctrl+s")
	w.see("Overview")
	w.see("Morning news again")
	w.print()

	// A note is added, renamed and deleted.
	w.tab("Notes")
	w.see("The notepad is empty")
	w.Press("a")
	w.write("Name", "seen")
	w.write("Text", "one article")
	w.press("Save")
	w.closed()
	w.see("one article")
	w.print()
	w.Press("m")
	w.see("Rename seen")
	w.Type("-before")
	w.press("Rename")
	w.closed()
	w.see("seen-before")
	w.Press("d")
	w.see("Delete the note seen-before")
	w.Press("y")
	w.see("The notepad is empty")

	w.tab("Runs")
	w.see("The job has not run yet")
	w.tab("Incidents")
	w.see("There are no incidents")
	w.tab("Outputs")
	w.see("This job has no outputs")

	// Removing the job returns to the list.
	w.tab("Overview")
	w.Press("d")
	w.see("Remove Morning news again?")
	w.Press("y")
	w.see("There are no scheduled jobs")
}

func TestRun(t *testing.T) {
	env := kittest.Start(t, Views()...)
	made(t, env, "Digest")
	w := open(t, env, "Digest", wide)
	w.see("Digest")

	// No model is set up, so the run fails. The dialog shows the error, and the failure creates an incident.
	w.Press("c")
	w.see("Wait for the result")
	w.write("Context", "Be brief.")
	w.Click(w.Get(utility.Query{Role: "switch", Label: "Wait for the result"}))
	w.press("Run")
	w.see("Failed")
	w.see("Close")
	w.print()
	w.press("Close")
	w.see("Why it failed")
	w.print()
	w.tab("Runs")
	w.see("Failed")
	w.print()
	w.tab("Outputs")
	w.print()
	w.tab("Incidents")
	w.see("has failed, most recently")
	w.print()
	w.Press("k")
	w.see("Acknowledged")
	w.Press("f")
	w.see("There are no open incidents")
}

func TestTabs(t *testing.T) {
	env := kittest.Start(t, Views()...)
	made(t, env, "Digest")
	for _, size := range []style.Size{wide, {W: 80, H: 24}} {
		w := open(t, env, "", size)
		w.see("Digest")
		w.print()
		w.tab("Inbox")
		w.see("The inbox is empty")
		w.tab("Incidents")
		w.see("There are no incidents")
		w.print()
		w.tab("Blueprints")
		w.see("Set up")
		w.print()
		w.tab("Suggestions")
		w.see("Schedule this job")
		w.print()
		w.tab("Status")
		w.see("Report")
		w.print()
		w.Unmount()
	}
}

func TestInbox(t *testing.T) {
	env := kittest.Start(t, Views()...)
	name, prompt, schedule, deliver := "Digest", "Say what is new.", "every 2h", "inbox"
	saved, err := service(env).Save(context.Background(), &cronv1.SaveRequest{
		Changes: &cronv1.Changes{Name: &name, Prompt: &prompt, Schedule: &schedule, Deliver: &deliver},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service(env).Run(context.Background(), &cronv1.RunRequest{Id: saved.GetJob().GetId(), Wait: true}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "inbox", wide)
	w.see("Mark as read")
	w.print()
	w.Press("u")
	w.see("Mark as unread")
	w.Press("u")
	w.see("Mark as read")
	w.Press("w")
	w.see("Mark as unread")
}

func TestTry(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "explain 0 9 * * 1-5", wide)
	w.see("Next runs")
	w.press("Choose")
	w.see("Africa/")
	w.print()
	w.Press("esc")
	w.gone("Africa/")
	w.write("Time zone", "Asia/Tokyo")
	w.see("9:00 AM JST")
	w.print()
}

func TestScheduler(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "status", wide)
	w.see("Report")
	w.Press("t")
	w.see("runs started")
}

func TestBlueprint(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "blueprint Weekly review", wide)
	w.see("Weekly review")
	w.see("Details to fill in")
	w.Press("a")
	w.see("Create job")
	w.print()
	w.Press("esc")
	w.gone("Create job")
	w.Unmount()

	w = open(t, env, "blueprint morning-brief", wide)
	w.see("Set up")
	w.Press("a")
	w.see("Create job")
	w.write("Name", "From a blueprint")
	w.press("Create job")
	w.see("Overview")
	w.see("From a blueprint")
	w.print()
}

func TestSuggestions(t *testing.T) {
	env := kittest.Start(t, Views()...)
	pending := func() []*cronv1.Suggestion {
		answer, err := service(env).Suggestions(context.Background(), &cronv1.SuggestionsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return answer.GetSuggestions()
	}
	w := open(t, env, "suggestions", wide)
	w.see("Forget accepted suggestions")
	w.Press("s")
	w.until("Nothing was added", true)
	all := pending()
	if len(all) < 2 {
		t.Fatalf("there are %d suggestions, want at least 2", len(all))
	}
	w.Press("a")
	w.see("is scheduled")
	w.Press("d")
	w.see("It will not be suggested again")
	w.Press("y")
	w.see("was dismissed")
	if left := pending(); len(left) != len(all)-2 {
		t.Fatalf("%d of %d suggestions are left, want two fewer", len(left), len(all))
	}
	w.Press("c")
	w.see("Forget which suggestions")
	w.Press("y")
	w.see("1 accepted")
	w.tab("Jobs")
	w.see("Scheduled")
}

func TestArguments(t *testing.T) {
	env := kittest.Start(t, Views()...)
	job := made(t, env, "Weekly digest")
	for arg, want := range map[string]string{
		"runs Weekly digest":              "The job has not run yet",
		"notepad \"weekly digest\" list":  "The notepad is empty",
		"outputs " + job.GetId() + " 2":   "This job has no outputs",
		"incidents Weekly digest":         "Incidents",
		"pause Weekly digest until 9am":   "Pause",
		"edit Weekly digest name=x":       "Save",
		"explain 0 9 * * 1-5":             "Next runs",
		"create \"every 3h\" Look around": "Look around",
		"inbox 20":                        "The inbox is empty",
		"delays":                          "Report",
		"Nonsense":                        "No job has the ID or name",
	} {
		w := open(t, env, arg, wide)
		w.see(want)
		w.Unmount()
	}
}

func TestParse(t *testing.T) {
	for arg, want := range map[string]place{
		"":                   {Tab: tabJobs},
		"runs":               {Tab: tabJobs},
		"inbox 20":           {Tab: tabInbox, Most: 20},
		"outputs My job 3":   {Page: pageJob, Tab: tabOutputs, Ref: "My job 3", Open: 3},
		"incidents":          {Tab: tabIncidents},
		"blueprint standup":  {Tab: tabBlueprints, Ref: "standup"},
		"explain every 2h":   {Page: pageTry, Ref: "every 2h"},
		"stop Digest reason": {Page: pageJob, Tab: tabOverview, Ref: "Digest reason"},
	} {
		if got := parse(arg); got != want {
			t.Errorf("parse(%q) = %+v, want %+v", arg, got, want)
		}
	}
}

// TestChanges checks that a save sends only the user's changes.
func TestChanges(t *testing.T) {
	job := &cronv1.Job{
		Name: "Digest", Schedule: "once at 2027-01-02 09:00", Grace: 5400, Pinned: true, Model: "a", Provider: "b",
		Triage: &cronv1.Triage{Criteria: "new", Threshold: 5}, RepeatTimes: 1, ContextFrom: []string{"x"},
	}
	was := draftOf(job)
	if was.Schedule != "2027-01-02T09:00" || was.Grace != "1h30m" {
		t.Fatalf("draftOf has the schedule %q and the late start %q", was.Schedule, was.Grace)
	}
	same, err := was.changes(was, false)
	if err != nil || kit.JSON(same) != "{}" {
		t.Fatalf("changes without edits = %s, %v", kit.JSON(same), err)
	}
	now := was
	now.Name, now.Uses, now.Grace, now.Times, now.Skills = "", modelFollow, "1d", "", "one\n\ntwo"
	got, err := now.changes(was, false)
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case got.Name == nil || got.GetName() != "":
		t.Error("the name was not cleared")
	case got.Pinned == nil || got.GetPinned() || got.Model != nil:
		t.Error("the job does not follow the jobs model again")
	case got.GetGrace() != 86400 || got.RepeatTimes == nil || got.GetRepeatTimes() != 0:
		t.Error("the numbers are wrong")
	case len(got.GetSkills().GetNames()) != 2 || got.Schedule != nil || got.Triage != nil:
		t.Errorf("the changes are wrong: %s", kit.JSON(got))
	}
}
