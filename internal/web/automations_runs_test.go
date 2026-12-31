package web

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
)

// onPage finds a part of the page that shows, for a condition in it.
func onPage(selector string) string {
	return "shown(" + quoted(selector) + ")"
}

// schedules returns the schedules the server has.
func schedules(r *rig) []*cronv1.Job {
	r.t.Helper()
	return ask(r, cronv1connect.NewCronServiceClient(r.Conn).List, &cronv1.ListRequest{}).GetJobs()
}

// ran returns the runs the server lists, those that go on first.
func ran(r *rig) []*runnerv1.Run {
	r.t.Helper()
	all := ask(r, runnerv1connect.NewRunnerServiceClient(r.Conn).List, &runnerv1.ListRequest{})
	return append(all.GetLive(), all.GetRecent()...)
}

// schedule makes a schedule over RPC, for a test that is about something else.
func schedule(r *rig, changes *cronv1.Changes) *cronv1.Job {
	r.t.Helper()
	return ask(r, cronv1connect.NewCronServiceClient(r.Conn).Save, &cronv1.SaveRequest{Changes: changes}).GetJob()
}

func TestSchedule(t *testing.T) {
	m := newModel(t)
	m.On("Count the open issues", say{Text: "There are 12 open issues, and 3 of them wait for you."})
	r := open(t, options{Path: "schedules", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("400")
	r.See("No schedule yet")
	r.Press("Escape", "n")
	r.Until("the field of the time", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'When it runs'`)

	// The server reads the time while it is typed, and refuses it on its field with what was typed still there.
	const refusal = `"banana" is not a valid duration. Use a value such as 30m, 2h, or 1d.`
	r.Type("every banana")
	r.Until("the server's words on the field", `document.activeElement.closest('.f').querySelector('.e')?.innerText === `+quoted(refusal)+` && document.activeElement.getAttribute('aria-invalid') === 'true'`)
	r.Reach("What the agent does")
	r.Type("Count the open issues")
	r.Reach("Name")
	r.Type("Issue count")
	r.Press("Enter")
	r.Until("the refusal of the save on the field", inDialog+`?.querySelector('.f .e')?.innerText === `+quoted(refusal)+` && !`+inDialog+`.querySelector('.outcome.bad')`)
	r.Until("everything that was typed", `(() => { const all = [...`+inDialog+`.querySelectorAll('input,textarea')].map(i => i.value); return ['every banana', 'Count the open issues', 'Issue count'].every(v => all.includes(v)) })()`)
	r.Shot("schedule-refused")
	if n := len(schedules(r)); n != 0 {
		t.Fatalf("The refused schedule is there: %d.", n)
	}

	r.ReachBack("When it runs")
	r.Clear()
	r.Type("every day at 09:00")
	r.Until("what it means and the next runs", inDialog+`?.querySelector('.meaning b')?.innerText.length > 5 && `+inDialog+`.querySelectorAll('.nexts li').length === 5`)
	r.Shot("schedule-new")
	r.Press("Enter")
	r.Eventually("the schedule", func() bool { return len(schedules(r)) == 1 })
	made := schedules(r)[0]
	if made.GetName() != "Issue count" || made.GetPrompt() != "Count the open issues" || made.GetState() != "scheduled" {
		t.Fatalf("The server has %v.", made)
	}
	next := made.GetNextRun().AsTime()
	if until := time.Until(next); until <= 0 || until > 24*time.Hour || next.Local().Format("15:04") != "09:00" {
		t.Fatalf("The server runs it next at %s.", next.Local())
	}
	r.Until("the schedule on the page", `!`+inDialog+` && `+onPage(".dh h2")+`?.innerText.startsWith('Issue count') && location.pathname.endsWith(`+quoted(made.GetId())+`)`)
	r.Until("its next run in this time zone", onPage(".facts")+`.innerText.includes(new Date(`+quoted(next.Format(time.RFC3339))+`).toLocaleTimeString('en', { hour: 'numeric', minute: '2-digit' }))`)

	// It runs now, and the run is under Runs with what it said.
	r.Press("r")
	r.Eventually("the run", func() bool { all := ran(r); return len(all) == 1 && all[0].GetState() == "done" })
	r.Until("the last run on the page", onPage(".facts")+`.innerText.includes('It went')`)
	r.Press("g", "a")
	r.Until("the runs", `location.pathname === '/webapp/runs'`)
	r.Until("the run with its output", onPage(".dh h2")+`?.innerText.startsWith('Issue count') && `+onPage(".spoken")+`?.innerText === 'There are 12 open issues, and 3 of them wait for you.'`)
	r.Until("what started it", onPage(".facts a")+`?.getAttribute('href').endsWith('/schedules/`+made.GetId()+`')`)
	r.Shot("run")
	// It runs once more from there.
	r.Reach("Run it again")
	r.Press("Enter")
	r.Eventually("the second run", func() bool { return len(ran(r)) == 2 && ran(r)[0].GetState() == "done" })
	r.Until("both runs", `document.querySelectorAll('.page:not([hidden]) .srv').length === 2`)

	// Its history, its output and a note that its runs share.
	r.Visit("schedules/" + made.GetId() + "?part=runs")
	r.Until("two runs on record", `document.querySelectorAll('.page:not([hidden]) .innertabs tbody tr[data-row]').length === 2`)
	r.Shot("schedule-history")
	r.Visit("schedules/" + made.GetId() + "?part=outputs")
	r.Until("the saved output", onPage(".innertabs .spoken")+`?.innerText.includes('There are 12 open issues')`)
	r.Visit("schedules/" + made.GetId() + "?part=notes")
	r.Reach("Add a note")
	r.Press("Enter")
	r.Until("the note", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'Name'`)
	r.Type("seen")
	r.Press("Tab")
	r.Type("issue 7")
	r.Reach("Save")
	r.Press("Enter")
	client := cronv1connect.NewCronServiceClient(r.Conn)
	r.Eventually("the note", func() bool {
		return ask(r, client.Notes, &cronv1.JobRequest{Id: made.GetId()}).GetNotes()["seen"] == "issue 7"
	})
	r.Until("the note on the page", `!`+inDialog+` && `+onPage(".note-text")+`?.innerText === 'issue 7'`)
	r.Reach("Change")
	r.Press("Enter")
	r.Until("the text", inDialog+` && document.activeElement.value === 'issue 7'`)
	r.ReachBack("Name")
	r.Clear()
	r.Type("last")
	r.Press("Enter")
	r.Eventually("the note under its new name", func() bool {
		notes := ask(r, client.Notes, &cronv1.JobRequest{Id: made.GetId()}).GetNotes()
		return len(notes) == 1 && notes["last"] == "issue 7"
	})

	// Paused it has no next run, and resumed it has one again.
	r.Until("no dialog", `!`+inDialog)
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("p")
	r.Eventually("the pause", func() bool { return schedules(r)[0].GetState() == "paused" })
	r.Until("no next run", onPage(".facts")+`.innerText.includes('None while it is paused')`)
	r.Shot("schedule-paused")
	r.Press("p")
	r.Eventually("the schedule again", func() bool { return schedules(r)[0].GetState() == "scheduled" && schedules(r)[0].GetNextRun() != nil })

	// A change sends what changed.
	r.Press("e")
	r.Until("the form", inDialog+` && document.activeElement.value.length > 3`)
	r.Clear()
	r.Type("every 2h")
	r.Until("the new meaning", inDialog+`?.querySelector('.meaning b')?.innerText.includes('2')`)
	r.Press("Enter")
	r.Eventually("the new time", func() bool {
		return schedules(r)[0].GetKind() == "interval" && schedules(r)[0].GetPrompt() == "Count the open issues"
	})
	r.Until("no dialog", `!`+inDialog)

	// Paused until a time the server does not know, then until one it does.
	r.Reach("More for this schedule")
	r.Press("Enter")
	r.Until("the menu", `document.activeElement.innerText === 'Run it with a note'`)
	r.Press("ArrowDown", "Enter")
	r.Until("the field", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'Until'`)
	r.Type("whenever")
	r.Press("Enter")
	r.Until("the refusal on the field", inDialog+`?.querySelector('.f .e')?.innerText.length > 10 && document.activeElement.value === 'whenever'`)
	r.Clear()
	r.Type("3h")
	r.Press("Enter")
	r.Eventually("the pause that ends", func() bool { return schedules(r)[0].GetState() == "paused" && schedules(r)[0].GetResumeAt() != nil })
	r.Until("no dialog", `!`+inDialog)

	// It goes after a question whose harmless answer has the focus.
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("Delete")
	r.Until("the question", inDialog+`?.innerText.includes('Remove Issue count?') && document.activeElement.innerText === 'Cancel'`)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("no schedule", func() bool { return len(schedules(r)) == 0 })
	r.See("No schedule yet")
}

// A result that does not arrive is shown as failed with the reason, on the run and on the schedule.
func TestFailedDelivery(t *testing.T) {
	m := newModel(t)
	m.On("Sum up the day", say{Text: "A quiet day."})
	r := open(t, options{Path: "schedules", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "runner.delivery_tries", Value: "1"})
	}})
	r.Allow("400")
	r.See("No schedule yet")
	folder := filepath.Join(filepath.Dir(r.Dir), "work", "digests")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	r.Press("Escape", "n")
	r.Until("the form", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'When it runs'`)
	r.Type("every day at 18:00")
	r.Reach("What the agent does")
	r.Type("Sum up the day")
	// The place is picked from what the server offers and completed.
	r.Reach("Where the result goes")
	r.Type("File")
	r.Until("the rest of the address", inDialog+`?.querySelector('.placerow input')?.placeholder === 'file path'`)
	r.Reach("Where the result goes: file path")
	r.Type(filepath.Join(folder, "day.md"))
	r.Reach("Create it")
	r.Press("Enter")
	r.Eventually("the schedule", func() bool {
		return len(schedules(r)) == 1 && schedules(r)[0].GetDeliver() == "file:"+filepath.Join(folder, "day.md")
	})
	r.Until("the schedule on the page", `!`+inDialog+` && `+onPage(".dh h2"))
	// The folder becomes a file, so nothing can be written into it.
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(folder, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("r")
	r.Eventually("the failed delivery", func() bool {
		all := ran(r)
		return len(all) == 1 && len(all[0].GetSent()) == 1 && all[0].GetSent()[0].GetError() != "" && !all[0].GetSent()[0].GetDelivered()
	})
	why := ran(r)[0].GetSent()[0].GetError()
	r.Until("the reason on the schedule", onPage(".why")+`?.innerText.includes('The last result did not arrive.')`)
	r.Visit("runs?show=undelivered")
	r.Until("the run in the list", onPage(".srv")+`?.innerText.includes('not delivered')`)
	r.Until("the delivery with its reason", onPage(".delivery")+`?.innerText.includes('failed') && `+onPage(".delivery .e")+`?.innerText === `+quoted(why))
	r.Until("the output all the same", onPage(".spoken")+`?.innerText === 'A quiet day.'`)
	r.Shot("run-undelivered")
}

// The model refuses, so the run fails. It says why and what to do, and the schedule does too.
func TestFailedRun(t *testing.T) {
	m := newModel(t)
	m.On("Look at the build", say{Fail: 400})
	r := open(t, options{Path: "runs", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		job := schedule(r, &cronv1.Changes{Name: new("Build watch"), Prompt: new("Look at the build"), Schedule: new("every day at 07:00"), Deliver: new("local")})
		ask(r, cronv1connect.NewCronServiceClient(r.Conn).Run, &cronv1.RunRequest{Id: job.GetId(), Wait: true})
	}})
	r.Allow("400")
	r.Until("the run", onPage(".why")+`?.innerText.length > 10`)
	r.Press("Escape")
	run := ran(r)[0]
	if run.GetState() != "failed" {
		t.Fatalf("The run is %s.", run.GetState())
	}
	r.Until("the server's reason", onPage(".why strong")+`.innerText === `+quoted(run.GetFailure()))
	r.Until("what to do", onPage(".why .help")+`.innerText.includes('Run it again')`)
	r.Shot("run-failed")
	r.Visit("schedules")
	r.Until("the reason on the schedule", onPage(".why")+`?.innerText.length > 10`)
	r.Shot("schedule-failed")
	r.Visit("schedules/" + schedules(r)[0].GetId() + "?part=incidents")
	r.Until("the failure", onPage(".innertabs .tabbody .line")+`?.innerText.length > 5`)
	r.Shot("schedule-incidents")
	if schedules(r)[0].GetIncident() == nil {
		return
	}
	r.Reach("I know")
	r.Press("Enter")
	r.Eventually("what the person knows", func() bool {
		all := ask(r, cronv1connect.NewCronServiceClient(r.Conn).Incidents, &cronv1.IncidentsRequest{}).GetIncidents()
		return len(all) == 1 && all[0].GetAcked() != nil
	})
}

// A run that goes on is stopped with a reason, which the record keeps.
func TestStopRun(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	m.On("Wait for the release", say{Text: "Never.", Until: hold})
	r := open(t, options{Path: "runs", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		job := schedule(r, &cronv1.Changes{Name: new("Release watch"), Prompt: new("Wait for the release"), Schedule: new("every day at 07:00"), Deliver: new("local")})
		ask(r, cronv1connect.NewCronServiceClient(r.Conn).Run, &cronv1.RunRequest{Id: job.GetId()})
	}})
	r.Until("the run", onPage(".dh h2")+`?.innerText.includes('running')`)
	r.Until("the number beside the place", `document.querySelector('.places a[aria-current] b')?.innerText === '1'`)
	r.Press("Escape")
	r.Shot("run-going")
	r.Press("x")
	r.Until("the question", inDialog+` && document.activeElement.matches('textarea')`)
	r.Type("The release is out")
	r.Reach("Stop the run")
	r.Press("Enter")
	r.Eventually("the stopped run", func() bool { all := ran(r); return len(all) == 1 && all[0].GetState() == "stopped" })
	if why := ran(r)[0].GetFailure(); !strings.Contains(why, "The release is out") {
		t.Errorf("The server keeps the reason %q.", why)
	}
	r.Until("the reason on the page", onPage(".why strong")+`?.innerText.includes('The release is out')`)
	r.Visit("runs?tab=record")
	r.Until("the record", onPage("tbody tr[data-row]"))
	r.Shot("record")
}

// The listing of places, a check of an address, and settings that belong here.
func TestPlacesAndSettings(t *testing.T) {
	r := open(t, options{Path: "runs?tab=places"})
	r.See("What there is")
	r.Press("Escape")
	r.Reach("Address")
	r.Type("github:nowhere")
	want := ask(r, runnerv1connect.NewRunnerServiceClient(r.Conn).Check, &runnerv1.CheckRequest{Addresses: "github:nowhere"}).GetProblem()
	r.See(want)
	r.Shot("places")
	config := configv1connect.NewConfigServiceClient(r.Conn)
	r.Visit("runs?tab=settings&setting=runner.kept_runs")
	r.Until("the row of the setting", row("runner.kept_runs")+`?.classList.contains('open') && document.activeElement === `+row("runner.kept_runs")+`.querySelector('.l')`)
	r.Press("Tab")
	r.Clear()
	r.Type("20")
	r.Press("Enter")
	r.Eventually("the setting", func() bool {
		return ask(r, config.Get, &configv1.GetRequest{Key: "runner.kept_runs"}).GetSetting().GetValue() == "20"
	})
}

// models returns the choices for the model of the schedules and the keys a choice sets, as the server declares both.
func models(r *rig) (choices []*configv1.Option, beside []string) {
	r.t.Helper()
	config := configv1connect.NewConfigServiceClient(r.Conn)
	return ask(r, config.Options, &configv1.OptionsRequest{Key: "cron.model"}).GetOptions(), ask(r, config.Get, &configv1.GetRequest{Key: "cron.model"}).GetSetting().GetPicker().GetBeside()
}

// The model for schedules is saved with the keys the server's choice names, as it names them. When it names a key it does not have, it refuses the
// save, the refusal stands on the field and nothing changed. When it names the right one, both settings are saved.
func TestModelForSchedules(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "runs", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("400", "404")
	r.See("Nothing has run on its own yet")
	r.Press("Escape")
	config := configv1connect.NewConfigServiceClient(r.Conn)
	all, _ := models(r)
	sets := all[slices.IndexFunc(all, func(o *configv1.Option) bool { return o.GetValue() == "model-b" })].GetSets()
	values := []*configv1.KeyValue{{Key: "cron.model", Value: "model-b"}}
	for key, v := range sets {
		values = append(values, &configv1.KeyValue{Key: key, Value: v})
	}
	r.Visit("schedules?tab=settings&setting=cron.model")
	r.Until("the choices", row("cron.model")+`?.classList.contains('open') && `+row("cron.model")+`.querySelectorAll('.models .m').length > 2`)
	r.Reach("Model")
	r.Press("Tab")
	r.Type("model-b")
	r.Until("the choice", row("cron.model")+`.querySelector('.models .m')?.innerText.includes('model-b')`)
	r.Press("Enter")
	r.Until("an answer", row("cron.model")+`.querySelector('.ed [role=alert]') || `+row("cron.model")+`.classList.contains('chg')`)
	r.Shot("model-for-schedules")
	saved := value(r, "cron.model") == "model-b"
	// The server is asked the same from here: what it says to these keys is what the page has to show.
	_, err := config.SetAll(t.Context(), &configv1.SetAllRequest{Values: values})
	if err == nil {
		if !saved {
			t.Fatal("The server takes the choice, and the page did not save it.")
		}
		for key, want := range sets {
			if got := value(r, key); strings.Trim(got, `"'`) != strings.Trim(want, `"'`) {
				t.Errorf("%s is %s, want %s.", key, got, want)
			}
		}
		t.Logf("The server took the keys %v.", sets)
		return
	}
	var refusal *connect.Error
	if !errors.As(err, &refusal) {
		t.Fatal(err)
	}
	if saved {
		t.Fatalf("The server refuses the choice (%s), and the model is saved.", refusal.Message())
	}
	r.Until("the server's words on the field", row("cron.model")+`.querySelector('.ed [role=alert]').innerText.includes(`+quoted(refusal.Message())+`)`)
	t.Logf("The server refused the keys %v: %s", sets, refusal.Message())
}

// A schedule on a model of its own gets the model and the provider the server's choice names.
func TestModelOfASchedule(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "schedules", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.See("No schedule yet")
	r.Press("Escape", "n")
	r.Until("the form", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'When it runs'`)
	r.Type("every 3h")
	r.Reach("What the agent does")
	r.Type("Look around")
	r.Reach("The model")
	r.Press("Enter")
	r.Reach("Model")
	r.Until("the choices", `document.activeElement.options.length > 2`)
	r.Type("model-b")
	r.Until("the choice", `document.activeElement.value.endsWith('model-b')`)
	r.Reach("Create it")
	r.Press("Enter")
	r.Eventually("the schedule", func() bool { return len(schedules(r)) == 1 })
	all, beside := models(r)
	want := all[slices.IndexFunc(all, func(o *configv1.Option) bool { return o.GetValue() == "model-b" })].GetSets()[beside[0]]
	if got := schedules(r)[0]; got.GetModel() != "model-b" || got.GetProvider() != strings.Trim(want, `"'`) {
		t.Errorf("The schedule runs on %s of %s, want model-b of %s.", got.GetModel(), got.GetProvider(), want)
	}
}

// Every section of the settings the place claims shows on the page that claims it, and a link to a setting in it leads there. A setting that the
// picker of another one sets has no row of its own, so none of those is asked for.
func TestSettingsOfAutomations(t *testing.T) {
	r := open(t, options{Path: "runs"})
	r.See("Nothing has run on its own yet")
	r.Press("Escape")
	all := ask(r, configv1connect.NewConfigServiceClient(r.Conn).List, &configv1.ListRequest{}).GetSettings()
	for _, claim := range []struct{ page, section string }{{"runs", "runner"}, {"schedules", "cron"}, {"schedules", "auxiliary.monitor"}, {"loops", "loops"}, {"webhooks", "webhooks"}, {"webhooks", "webhook_listener"},
		{"batches", "batch"}, {"batches", "trajectories"}, {"batches", "auxiliary.trajectory_summary"}} {
		i := slices.IndexFunc(all, func(s *configv1.Setting) bool {
			return strings.HasPrefix(s.GetKey(), claim.section+".") && !s.GetCustom() && !s.GetInternal() && s.GetCoveredBy() == ""
		})
		if i < 0 {
			t.Errorf("The server has no setting under %s.", claim.section)
			continue
		}
		key := all[i].GetKey()
		r.Eval(`import('/webapp/js/shell/nav.js').then(m => { m.openSetting(`+quoted(key)+`) })`, nil)
		r.Until(key+" on "+claim.page, `location.pathname === '/webapp/`+claim.page+`' && `+row(key)+`?.classList.contains('open')`)
	}
}

// What a run answered is text of the outside. HTML in it shows as text and does nothing, and a link in it goes the way the window opens every link
// of the outside, once the person follows it.
func TestAnswerIsUntrusted(t *testing.T) {
	m := newModel(t)
	const html = `<img src=x onerror="window.owned = 1"><b>loud</b><script>window.owned = 2</script>`
	m.On("Read the feed", say{Text: "## News\n\n- **One** thing in [the list](https://news.example/list)\n\n" + html + "\n\n[a trap](javascript:window.owned=3)"})
	r := open(t, options{Path: "runs", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		job := schedule(r, &cronv1.Changes{Name: new("Feed"), Prompt: new("Read the feed"), Schedule: new("every day at 07:00"), Deliver: new("local")})
		ask(r, cronv1connect.NewCronServiceClient(r.Conn).Run, &cronv1.RunRequest{Id: job.GetId(), Wait: true})
	}})
	r.Until("the answer as Markdown", onPage(".spoken .hd")+`?.innerText === 'News' && `+onPage(".spoken li strong")+`?.innerText === 'One'`)
	r.Press("Escape")
	r.Until("the HTML as text", onPage(".spoken")+`.innerText.includes(`+quoted(html)+`) && !`+onPage(".spoken img, .spoken b, .spoken script"))
	r.Shot("run-markdown")
	r.Eval(`(() => { window.went = []; window.open = (to) => { window.went.push(String(to)); return null } })()`, nil)
	var there string
	r.Eval(`location.href`, &there)
	r.Reach("the list")
	r.Press("Enter")
	r.Until("the link opened by the window", `window.went.length === 1 && window.went[0] === 'https://news.example/list'`)
	r.See("The page opened in a new tab.")
	r.Until("no link that runs something", `![...document.querySelectorAll('.page:not([hidden]) .spoken a, .page:not([hidden]) .spoken [role=link]')].some(a => a.innerText.includes('a trap')) && location.href === `+quoted(there)+` && window.owned === undefined`)
}
