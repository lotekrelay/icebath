package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	batchv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1/batchv1connect"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	loopsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1/loopsv1connect"
	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1/webhooksv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
)

// automated are the pages of Automations, with what shows once each is ready.
var automated = []struct{ name, path, ready string }{
	{"runs", "runs", onPage(".delivery") + ` || ` + onPage(".spoken")},
	{"deliveries", "runs?tab=deliveries", onPage(".grid tbody tr")},
	{"destinations", "runs?tab=places", `document.querySelectorAll('.page:not([hidden]) .line').length > 4`},
	{"record", "runs?tab=record", onPage("tbody tr[data-row]")},
	{"runs-settings", "runs?tab=settings", `document.querySelectorAll('.page:not([hidden]) .set').length > 5`},
	{"schedules", "schedules", onPage(".innertabs .kv")},
	{"schedule-history", "schedules?part=runs", onPage(".innertabs tbody tr")},
	{"inbox", "schedules?tab=inbox", onPage(".spoken")},
	{"ideas", "schedules?tab=ideas", onPage(".idea")},
	{"loops", "loops", onPage(".innertabs, .part")},
	{"webhooks", "webhooks?part=calls", onPage(".innertabs tbody tr[data-row]")},
	{"webhook-setup", "webhooks?part=setup", onPage(".steps-list li")},
	{"batches", "batches?part=rows", onPage(".innertabs tbody tr[data-row]")},
	{"batch-numbers", "batches?part=numbers", onPage(".innertabs .kv")},
	{"training", "batches?tab=data", onPage("tbody tr[data-row]")},
}

// busy reports whether a reply goes on in any conversation.
func busy(r *rig) bool {
	for _, s := range ask(r, agentv1connect.NewAgentServiceClient(r.Conn).Live, &agentv1.LiveRequest{}).GetSessions() {
		if s.GetBusy() {
			return true
		}
	}
	return false
}

// prepared waits for the server while no browser is open yet. The work it waits for is a chain of runs, which takes long on a busy computer.
func prepared(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(2 * time.Minute); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("The server never had %s.", what)
		}
	}
}

// fillAutomations gives the server some of everything the place shows.
func fillAutomations(t *testing.T, r *rig, m *model, at string) {
	t.Helper()
	m.Connect(t, r.Conn)
	m.On("open pull requests", say{Text: "Four pull requests are open.\n\n1. #812 Retry a webhook that timed out. It waits for you.\n2. #809 Shorter start of the server. Two reviews, both good.\n3. #801 New words for the errors of the sandbox. The author has to answer.\n4. #796 Update of the toolchain. Its checks fail on Windows.\n\nThe oldest of them is nine days old."})
	m.On("what is on today", say{Text: "Two meetings, at 10:00 and at 15:30. The release goes out in between."})
	m.On("nightly build", say{Fail: 400})
	m.On("Keep the build green", say{Text: "Every check passes. There is nothing to fix."})
	m.On("The issue", say{Text: "It is a mistake in the manual, in the part on webhooks. I wrote a fix."})
	m.On("rune", say{Think: "It is a code point.", Text: "A rune is a number that stands for one character."})
	config := configv1connect.NewConfigServiceClient(r.Conn)
	ask(r, config.SetAll, &configv1.SetAllRequest{Consented: true, Values: []*configv1.KeyValue{{Key: "webhook_listener.address", Value: at}, {Key: "webhook_listener.enabled", Value: "true"}}})
	cron := cronv1connect.NewCronServiceClient(r.Conn)
	run := func(changes *cronv1.Changes) *cronv1.Job {
		job := schedule(r, changes)
		ask(r, cron.Run, &cronv1.RunRequest{Id: job.GetId(), Wait: true})
		return job
	}
	run(&cronv1.Changes{Name: new("Morning brief"), Prompt: new("Tell me what is on today and what is late."), Schedule: new("every weekday at 08:00"), Deliver: new("inbox")})
	run(&cronv1.Changes{Name: new("Nightly build"), Prompt: new("Look at the nightly build and say what broke."), Schedule: new("every day at 04:30"), Deliver: new("local")})
	paused := schedule(r, &cronv1.Changes{Name: new("Weekly numbers"), Prompt: new("Put the numbers of the week into a table."), Schedule: new("every monday at 09:00"), Deliver: new("local")})
	ask(r, cron.Pause, &cronv1.JobRequest{Id: paused.GetId(), Reason: "On holiday until January"})
	schedule(r, &cronv1.Changes{Name: new("Disk space"), Prompt: new("Say when less than 20 GB are free."), Schedule: new("every 2h"), Deliver: new("local")})
	ask(r, cron.Catalog, &cronv1.CatalogRequest{})

	hooks := webhooksv1connect.NewWebhooksServiceClient(r.Conn)
	saved := ask(r, hooks.Save, &webhooksv1.SaveRequest{Hook: &webhooksv1.Hook{Name: "issues", Description: "New issues of the manual", Events: []string{"issues", "issue_comment"}, Prompt: "The issue {issue.title} came in. Look at it and suggest a fix."}})
	ask(r, hooks.Save, &webhooksv1.SaveRequest{Hook: &webhooksv1.Hook{Name: "releases", Description: "Tells the chat about a release", Prompt: "{release.name} is out.", Deliver: "notice", DeliverOnly: true, Disabled: true}})
	prepared(t, "the listener", func() bool { return ask(r, hooks.List, &webhooksv1.ListRequest{}).GetListener().GetListening() })
	if code := post(t, saved.GetHook().GetUrl(), saved.GetSecret(), "issues", `{"issue": {"title": "Wrong port in the manual"}}`); code != http.StatusAccepted {
		t.Fatalf("The webhook answered %d.", code)
	}
	post(t, saved.GetHook().GetUrl(), saved.GetSecret(), "push", `{}`)
	post(t, saved.GetHook().GetUrl(), "wrong", "issues", `{}`)

	looping := begin(r, "Keep the build green")
	prepared(t, "the conversation", func() bool { return strings.Contains(strings.Join(m.Asked(), " "), "Keep the build green") && !busy(r) })
	ask(r, loopsv1connect.NewLoopsServiceClient(r.Conn).SetLoop, &loopsv1.SetLoopRequest{Session: looping, Prompt: "Keep the build green. Fix what fails and say what it was.", Every: "30m", Until: "the release is out", Times: 20})
	prepared(t, "its first round", func() bool { return loops(r)[0].GetRuns() == 1 && !loops(r)[0].GetRunning() })

	ask(r, batchv1connect.NewBatchServiceClient(r.Conn).Start, &batchv1.StartRequest{Options: &batchv1.Options{Name: "go-questions", Workers: 1, Dataset: dataset(t, "What is a rune?", "Why is a rune not a byte?", "How many bytes has a rune in UTF-8?", "How do I count the runes of a string?")}})
	prepared(t, "the batch", func() bool {
		all := ask(r, runnerv1connect.NewRunnerServiceClient(r.Conn).Jobs, &runnerv1.JobsRequest{Owner: "batches"}).GetJobs()
		return len(all) == 1 && all[0].GetState() == "done"
	})
	run(&cronv1.Changes{Name: new("Review queue"), Prompt: new("List the open pull requests, the oldest first, and say which wait for me."), Schedule: new("every weekday at 09:30"), Deliver: new("file:~/reviews.md, notice"), Skills: &cronv1.Names{Names: []string{}}})
	prepared(t, "every run over", func() bool {
		return len(ask(r, runnerv1connect.NewRunnerServiceClient(r.Conn).List, &runnerv1.ListRequest{}).GetLive()) == 0
	})
}

// TestAutomationsLook draws every page of the place in the dark, in the light and on a phone, filled, and looks for what is wrong with each.
func TestAutomationsLook(t *testing.T) {
	for _, as := range []struct {
		name string
		options
	}{{"dark", options{}}, {"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(as.name, func(t *testing.T) {
			m := newModel(t)
			at := freeAddress(t)
			as.Path, as.Prepare = "runs", func(r *rig) { fillAutomations(t, r, m, at) }
			r := open(t, as.options)
			r.Until("the runs", onPage(".srv"))
			r.Press("Escape")
			for _, look := range automated {
				r.Visit(look.path)
				r.Until(look.name, `(`+look.ready+`) && !`+onPage(".skel"))
				r.Shot("look-" + as.name + "-" + look.name)
				var wrong, far []string
				r.Eval(faults, &wrong)
				r.Eval(unreached, &far)
				if len(wrong) > 0 {
					t.Errorf("%s:\n  %s", look.name, strings.Join(wrong, "\n  "))
				}
				if len(far) > 0 {
					t.Errorf("%s: the keyboard does not reach\n  %s", look.name, strings.Join(far, "\n  "))
				}
			}
			for _, form := range []struct{ name, path, open, title string }{{"schedule", "schedules", "n", "New schedule"}, {"schedule-change", "schedules", "e", "Change "}, {"loop", "loops", "n", "New loop"}, {"webhook", "webhooks", "n", "New webhook"}, {"batch", "batches", "n", "New batch"}} {
				// Every page of the place was open before, and none of them takes the key.
				r.Visit(form.path)
				r.Until("the page", `location.pathname === '/webapp/`+form.path+`' && `+onPage(".srv")+` && !`+onPage(".skel"))
				r.Eval(`document.activeElement.blur()`, nil)
				r.Press(form.open)
				r.Until("the form "+form.title, inDialog+`?.querySelector('h2')?.innerText.startsWith(`+quoted(form.title)+`) && `+inDialog+`.querySelector('form') && !`+inDialog+`.querySelector('.skel')`)
				r.Shot("look-" + as.name + "-form-" + form.name)
				r.Eval(inDialog+`.querySelectorAll('details').forEach(d => { d.open = true })`, nil)
				r.Until("all of it", `!`+inDialog+`.querySelector('.skel')`)
				var wrong []string
				r.Eval(faults, &wrong)
				if len(wrong) > 0 {
					t.Errorf("The form %s:\n  %s", form.name, strings.Join(wrong, "\n  "))
				}
				r.Shot("look-" + as.name + "-form-" + form.name + "-open")
				r.Press("Escape")
				r.Until("no dialog", `!`+inDialog)
			}
		})
	}
}
