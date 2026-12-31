package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/hooksig"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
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
	trajectoriesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1/trajectoriesv1connect"
)

// loops returns the loops and heartbeats the server has.
func loops(r *rig) []*loopsv1.Loop {
	r.t.Helper()
	return ask(r, loopsv1connect.NewLoopsServiceClient(r.Conn).List, &loopsv1.ListRequest{}).GetLoops()
}

func TestLoop(t *testing.T) {
	m := newModel(t)
	m.On("Look at the build", say{Text: "The build is green."})
	r := open(t, options{Path: "loops", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("400")
	r.See("No conversation goes on by itself")
	r.Press("Escape", "n")
	r.Until("the message", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'What it sends'`)
	r.Type("Look at the build")
	r.Reach("How often")
	r.Clear()
	r.Type("often")
	r.Press("Enter")
	r.Until("the server's refusal with what was typed", inDialog+`?.querySelector('.outcome.bad')?.innerText.includes('often is not a valid duration') && [...`+inDialog+`.querySelectorAll('input')].some(i => i.value === 'often')`)
	r.Shot("loop-refused")
	r.ReachBack("How often")
	r.Clear()
	r.Type("1h")
	r.Press("Enter")
	r.Eventually("the loop", func() bool {
		all := loops(r)
		return len(all) == 1 && all[0].GetState() == "active" && all[0].GetPrompt() == "Look at the build" && all[0].GetIntervalSeconds() == 3600
	})
	r.Until("the loop on the page", `!`+inDialog+` && `+onPage(".dh h2")+`?.innerText.length > 5`)
	r.Eventually("its first round", func() bool { return loops(r)[0].GetRuns() == 1 && !loops(r)[0].GetRunning() })
	r.Until("the round on the page", `[...document.querySelectorAll('.page:not([hidden]) tbody tr[data-row]')].some(e => e.innerText.includes('completed'))`)
	r.Shot("loop")

	r.Press("p")
	r.Eventually("the pause", func() bool { return loops(r)[0].GetState() == "paused" })
	r.Until("why it does not run", onPage(".why")+`?.innerText.includes('It is paused.')`)
	r.Press("p")
	r.Eventually("the loop again", func() bool { return loops(r)[0].GetState() == "active" })
	r.Until("the button", `[...document.querySelectorAll('.page:not([hidden]) .acts .btn')].some(b => b.innerText.startsWith('Pause'))`)
	r.Press("x")
	r.Eventually("the stop", func() bool { return loops(r)[0].GetState() == "done" })
	r.Until("why it ended", onPage(".why")+`?.innerText.includes('It ended.') && `+onPage(".why")+`.innerText.includes(`+quoted(loops(r)[0].GetReason())+`)`)
	r.Shot("loop-ended")

	// The folders its rounds may change, then a heartbeat beside it in the same conversation.
	folder := scratch(t)
	r.Press("f")
	r.Until("the folders", inDialog+` && document.activeElement.matches('textarea')`)
	r.Type(folder)
	r.Reach("Save")
	r.Press("Enter")
	r.Eventually("the folder", func() bool { return len(loops(r)[0].GetWritable()) == 1 })
	r.Until("no dialog", `!`+inDialog)
	session := loops(r)[0].GetSession()
	r.Visit("loops?new=" + session)
	r.Until("the form with the conversation", inDialog+`?.querySelector('select')?.value === `+quoted(session))
	r.Until("the message", `document.activeElement.matches('textarea')`)
	r.Type("Say when nobody did anything")
	r.ReachBack("A loop")
	r.Press("ArrowRight", "Space")
	r.Reach("How often")
	r.Clear()
	r.Type("30m")
	r.Press("Enter")
	r.Eventually("the heartbeat", func() bool { return len(loops(r)) == 2 })
	r.Until("both", `!`+inDialog+` && document.querySelectorAll('.page:not([hidden]) .srv').length === 2`)
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("Delete")
	r.Until("the question", inDialog+`?.innerText.includes('Remove the heartbeat')`)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("the loop alone", func() bool { return len(loops(r)) == 1 && loops(r)[0].GetKind() == "loop" })
}

// freeAddress returns a loopback address nothing listens on.
func freeAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// post sends a webhook an event, signed with a secret.
func post(t *testing.T, address, secret, event, body string) int {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, address, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-GitHub-Event", event)
	hooksig.Sign(hooksig.Generic, request.Header, []byte(body), secret, time.Now())
	answer, err := (&http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{}}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	answer.Body.Close()
	return answer.StatusCode
}

func TestWebhook(t *testing.T) {
	m := newModel(t)
	m.On("Look at the issue", say{Text: "It is a typo in the manual."})
	at := freeAddress(t)
	r := open(t, options{Path: "webhooks", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "webhook_listener.address", Value: at})
	}})
	r.Allow("400")
	client := webhooksv1connect.NewWebhooksServiceClient(r.Conn)
	listed := func() *webhooksv1.ListResponse { return ask(r, client.List, &webhooksv1.ListRequest{}) }

	// The listener is off, which the page says before anything else, and turns on.
	r.See("The listener is off, so no event arrives.")
	r.Press("Escape")
	r.Shot("webhooks-off")
	// The server asks first, in its own words. No is the answer with the focus, and it changes nothing.
	words := ask(r, configv1connect.NewConfigServiceClient(r.Conn).Get, &configv1.GetRequest{Key: "webhook_listener.enabled"}).GetSetting().GetConsent()
	if words == "" {
		t.Fatal("The server asks nothing before the listener is turned on.")
	}
	r.Reach("Turn it on")
	r.Press("Enter")
	r.Until("the server's question", inDialog+`?.innerText.includes(`+quoted(words)+`) && document.activeElement.innerText.startsWith('Cancel')`)
	r.Shot("webhooks-question")
	r.Press("Enter")
	r.Until("no question", `!`+inDialog)
	r.still()
	if listed().GetListener().GetEnabled() {
		t.Fatal("No turned the listener on.")
	}
	r.Reach("Turn it on")
	r.Press("Enter")
	r.Until("the server's question", inDialog+`?.innerText.includes(`+quoted(words)+`)`)
	r.Reach("Turn on")
	r.Press("Enter")
	r.Eventually("the listener", func() bool { l := listed().GetListener(); return l.GetEnabled() && l.GetListening() })
	r.Gone("The listener is off, so no event arrives.")

	// A name the server refuses stays in its field with the server's sentence.
	r.Press("n")
	r.Until("the name", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'Name'`)
	r.Type("My Hook!")
	r.Reach("What the agent does with it")
	r.Type("Look at the issue {issue.title}")
	r.Reach("Create it")
	r.Press("Enter")
	r.Until("the refusal on the name", inDialog+`?.querySelector('.f .e')?.innerText.startsWith('Invalid webhook name') && `+inDialog+`.querySelector('input').value === 'My Hook!'`)
	r.Shot("webhook-refused")
	r.ReachBack("Name")
	r.Clear()
	r.Type("issues")
	r.Press("Enter")
	r.Eventually("the webhook", func() bool { return len(listed().GetHooks()) == 1 })
	r.Until("the secret", inDialog+`?.innerText.includes('This is the only time the secret shows.')`)
	r.Shot("webhook-secret")
	var secret string
	r.Eval(inDialog+`.querySelector('[aria-label=Secret]').innerText`, &secret)
	if len(secret) < 20 {
		t.Fatalf("The page shows the secret %q.", secret)
	}
	r.Reach("I have copied it")
	r.Press("Enter")
	r.Until("no dialog", `!`+inDialog)

	// Nothing has it any more: not the page, not the browser, not after a reload.
	hidden := func(when string) {
		t.Helper()
		var there bool
		r.Eval(`(document.documentElement.outerHTML + [...document.querySelectorAll('input,textarea')].map(i => i.value).join(' ') + JSON.stringify({ ...localStorage, ...sessionStorage }) + location.href).includes(`+quoted(secret)+`)`, &there)
		if there {
			t.Fatalf("The secret is still there %s.", when)
		}
	}
	hidden("after the dialog closed")
	r.Go("http://" + r.Address + "/webapp/webhooks/issues?part=setup")
	r.Until("how it is set up", onPage(".steps-list li"))
	hidden("after a reload")
	r.Shot("webhook-setup")

	// An event signed with it starts a run, and one signed with another secret is refused and listed.
	hook := listed().GetHooks()[0]
	if code := post(t, hook.GetUrl(), secret, "issues", `{"issue": {"title": "Typo in the manual"}}`); code != http.StatusAccepted {
		t.Fatalf("The webhook answered %d.", code)
	}
	r.Eventually("the run", func() bool {
		all := ran(r)
		return len(all) == 1 && all[0].GetState() == "done" && all[0].GetSource() == "webhook"
	})
	if asked := strings.Join(m.Asked(), " "); !strings.Contains(asked, "Typo in the manual") {
		t.Errorf("The agent was asked %s.", asked)
	}
	r.Visit("webhooks/issues")
	r.Until("the call", onPage(".innertabs tbody tr[data-row]")+`?.innerText.includes('accepted')`)
	post(t, hook.GetUrl(), "not the secret", "issues", `{}`)
	r.Until("the refused call", `[...document.querySelectorAll('.page:not([hidden]) .innertabs tbody tr[data-row]')].some(e => e.innerText.includes('refused'))`)

	// A test from the page, whose answer shows.
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("t")
	r.Until("the form", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'Event'`)
	r.Type("ping")
	r.Press("Enter")
	r.Until("the answer", inDialog+`?.querySelector('.outcome')?.innerText.includes('It answered 202.')`)
	r.Shot("webhook-test")
	r.Press("Escape")
	r.Until("no dialog", `!`+inDialog)
	r.Shot("webhook")

	// Another secret, shown once as well. The one before it works for a while.
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("s")
	r.Until("the question", inDialog+`?.innerText.includes('Make a new secret for issues?')`)
	r.Reach("Make it")
	r.Press("Enter")
	r.Until("the new secret", inDialog+`?.innerText.includes('The new secret of issues')`)
	before := secret
	r.Eval(inDialog+`.querySelector('[aria-label=Secret]').innerText`, &secret)
	if secret == before || len(secret) < 20 {
		t.Fatalf("The new secret is %q.", secret)
	}
	r.Press("Escape")
	r.Until("no dialog", `!`+inDialog)
	hidden("after it was made anew")
	if listed().GetHooks()[0].GetPreviousUntil() == nil {
		t.Error("The server does not take the old secret for a while.")
	}
	if code := post(t, hook.GetUrl(), secret, "issues", `{"issue": {"title": "Another"}}`); code != http.StatusAccepted {
		t.Errorf("The webhook answered %d to the new secret.", code)
	}

	// Off it refuses, and a removal asks first.
	r.Press("p")
	r.Eventually("the webhook off", func() bool { return listed().GetHooks()[0].GetDisabled() })
	r.Until("the state", onPage(".dh h2")+`.innerText.includes('off')`)
	if code := post(t, hook.GetUrl(), secret, "issues", `{}`); code != http.StatusForbidden {
		t.Errorf("The webhook that is off answered %d.", code)
	}
	r.Press("e")
	r.Until("the form", inDialog+` && document.activeElement.value === 'issues'`)
	r.Reach("What it is for")
	r.Type("Issues of the manual")
	r.Press("Enter")
	r.Eventually("the change", func() bool {
		h := listed().GetHooks()[0]
		return h.GetDescription() == "Issues of the manual" && h.GetPrompt() == "Look at the issue {issue.title}" && h.GetDisabled()
	})
	r.Until("no dialog", `!`+inDialog)
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("Delete")
	r.Until("the question", inDialog+`?.innerText.includes('Remove issues?') && document.activeElement.innerText === 'Cancel'`)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("no webhook", func() bool { return len(listed().GetHooks()) == 0 })
}

// dataset writes a file of prompts.
func dataset(t *testing.T, prompts ...string) string {
	t.Helper()
	var b strings.Builder
	for _, prompt := range prompts {
		line, err := json.Marshal(map[string]string{"prompt": prompt})
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s\n", line)
	}
	path := filepath.Join(scratch(t), "manual.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBatch(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	m.On("first question", say{Think: "It is easy.", Text: "The first answer."})
	m.On("second question", say{Think: "It takes long.", Text: "The second answer.", Until: hold})
	m.On("third question", say{Think: "It is easy.", Text: "The third answer."})
	prompts := dataset(t, "The first question", "The second question", "The third question")
	r := open(t, options{Path: "batches", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("400", "409")
	client := batchv1connect.NewBatchServiceClient(r.Conn)
	jobs := func() []*runnerv1.Job {
		return ask(r, runnerv1connect.NewRunnerServiceClient(r.Conn).Jobs, &runnerv1.JobsRequest{Owner: "batches"}).GetJobs()
	}
	rowsOf := func(state string) int {
		return int(ask(r, client.Rows, &batchv1.RowsRequest{Name: "manual", State: state}).GetTotal())
	}
	r.See("No batch yet")
	r.Press("Escape", "n")
	r.Until("the file", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'File'`)
	r.Type("/nowhere/prompts.jsonl")
	r.Press("Enter")
	r.Until("the refusal on the file", inDialog+`?.querySelector('.f .e')?.innerText.includes('/nowhere/prompts.jsonl') && document.activeElement.value === '/nowhere/prompts.jsonl'`)
	r.Shot("batch-refused")
	r.Clear()
	r.Type(prompts)
	r.Reach("How it runs")
	r.Press("Enter")
	r.Reach("At the same time")
	r.Type("1")
	r.Reach("Rows in one go")
	r.Type("1")
	r.Shot("batch-new")
	r.Press("Enter")
	r.Eventually("the batch", func() bool { all := jobs(); return len(all) == 1 && all[0].GetId() == "manual" })
	r.Eventually("the row that takes long", func() bool { return rowsOf("done") == 1 && rowsOf("running") == 1 })
	r.Until("how far it is", `!`+inDialog+` && `+onPage(".jobbar")+`?.innerText.includes('1 of 3')`)
	r.Until("its rows", `[...document.querySelectorAll('.page:not([hidden]) .innertabs tbody tr[data-row]')].some(e => e.innerText.includes('running'))`)
	r.Shot("batch")

	// Stopped it keeps what is done, and it goes on from there to its end, which is told wherever the person is.
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("x")
	r.Eventually("the batch stopped", func() bool {
		return !jobs()[0].GetStoppable() && jobs()[0].GetResumable() && jobs()[0].GetState() != "running"
	})
	r.Until("the state", onPage(".jobbar .st")+` && [...document.querySelectorAll('.page:not([hidden]) .acts .btn')].some(b => b.innerText.startsWith('Go on'))`)
	r.Shot("batch-stopped")
	close(hold)
	r.Press("u")
	r.Eventually("the end", func() bool { return jobs()[0].GetState() == "done" && rowsOf("done") == 3 })
	r.Until("the notice of the end", `[...document.querySelectorAll('.toast')].some(e => e.innerText.includes('manual'))`)
	if n := strings.Count(strings.Join(m.Asked(), " "), "The first question"); n != 1 {
		t.Errorf("The first row ran %d times.", n)
	}
	r.Until("all of it", onPage(".jobbar")+`.innerText.includes('3 of 3')`)

	// What it made: the numbers, the log, and the trajectories in the list of training data.
	r.Visit("batches/manual?part=numbers")
	r.Until("the numbers", onPage(".innertabs .kv")+`?.innerText.includes('With reasoning')`)
	r.Shot("batch-numbers")
	r.Visit("batches/manual?part=data")
	r.Until("the file", onPage(".innertabs .kv")+`?.innerText.includes('.jsonl')`)
	r.Eval(`(() => { window.saved = []; const make = URL.createObjectURL; URL.createObjectURL = (b) => { b.text().then(t => window.saved.push(t)); return make.call(URL, b) } })()`, nil)
	r.Reach("Save them to this computer")
	r.Press("Enter")
	r.Until("the saved trajectories", `window.saved.length === 1 && window.saved[0].trim().split('\n').length === 3 && window.saved[0].trim().split('\n').every(l => JSON.parse(l)) && window.saved[0].includes('The second answer.')`)
	r.See("3 trajectories are saved.")
	r.Shot("batch-data")
	r.Visit("batches?tab=data")
	r.Until("the file among the training data", onPage("tbody tr[data-row]"))
	files := ask(r, trajectoriesv1connect.NewTrajectoriesServiceClient(r.Conn).Files, &trajectoriesv1.FilesRequest{})
	if len(files.GetFiles()) == 0 || files.GetSaving() {
		t.Fatalf("The server has %v.", files)
	}
	r.ReachBack("Keep every conversation")
	r.Press("Space")
	r.Eventually("the conversations kept", func() bool {
		return ask(r, trajectoriesv1connect.NewTrajectoriesServiceClient(r.Conn).Files, &trajectoriesv1.FilesRequest{}).GetSaving()
	})
	r.Shot("training")
	// A compression without a tokenizer is refused, and an upload needs the token first.
	r.Reach("Compress")
	r.Press("Enter")
	r.Until("the form", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'Tokenizer'`)
	r.Press("Enter")
	r.Until("the refusal", inDialog+`?.querySelector('.outcome.bad')?.innerText.includes('tokenizer')`)
	r.Shot("compress-refused")
	r.Press("Escape")
	r.Until("no dialog", `!`+inDialog)
	r.Reach("Upload")
	r.Press("Enter")
	r.Until("what the place asks for", inDialog+`?.querySelector('input[type=password]') && `+inDialog+`.querySelector('.btn.go').disabled`)
	r.Shot("upload")
	r.Press("Escape")
	r.Until("no dialog", `!`+inDialog)

	r.Visit("batches/manual")
	r.Until("the batch", onPage(".dh h2")+`?.innerText.startsWith('manual')`)
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("Delete")
	r.Until("what goes with it", inDialog+`?.innerText.includes('Remove manual?') && `+inDialog+`.innerText.includes(`+quoted(jobs()[0].GetDeletes())+`)`)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("no batch", func() bool { return len(jobs()) == 0 })
}

// Prompts written in the page go into a file on the server, and a browser of the password is told how it may do that.
func TestBatchFromHere(t *testing.T) {
	t.Run("link", func(t *testing.T) {
		m := newModel(t)
		r := open(t, options{Path: "batches", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
		r.See("No batch yet")
		r.Press("Escape", "n")
		writePrompts(r)
		r.Eventually("both rows", func() bool {
			all := ask(r, runnerv1connect.NewRunnerServiceClient(r.Conn).Jobs, &runnerv1.JobsRequest{Owner: "batches"}).GetJobs()
			return len(all) == 1 && all[0].GetId() == "mine" && all[0].GetTotal() == 2 && all[0].GetState() != "running"
		})
	})
	t.Run("password", func(t *testing.T) {
		m := newModel(t)
		r := open(t, options{Door: true, Path: "batches", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
		r.Allow("401", "403")
		r.Until("the door", `document.activeElement?.id === 'door-password'`)
		r.Type(password(r))
		r.Press("Enter")
		r.See("No batch yet")
		r.Press("n")
		writePrompts(r)
		r.Until("the refusal and the way", inDialog+`?.querySelector('.outcome.bad') && `+inDialog+`.innerText.includes('Open this page from the terminal')`)
		r.Shot("batch-password")
	})
}

func writePrompts(r *rig) {
	r.t.Helper()
	r.Until("the form", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'File'`)
	r.ReachBack("A file on the server")
	r.Press("End", "Space")
	r.Reach("Prompts")
	r.Type("What is a rune?")
	r.Press("Enter")
	r.Type("What is a slice?")
	r.Reach("Name")
	r.Type("mine")
	r.Press("Enter")
}

// The ideas, the templates, the inbox and the scheduler's own state.
func TestIdeasAndInbox(t *testing.T) {
	m := newModel(t)
	m.On("Good morning", say{Text: "Nothing is on today."})
	r := open(t, options{Path: "schedules", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		job := schedule(r, &cronv1.Changes{Name: new("Morning"), Prompt: new("Good morning"), Schedule: new("every day at 07:00"), Deliver: new("inbox")})
		ask(r, cronv1connect.NewCronServiceClient(r.Conn).Run, &cronv1.RunRequest{Id: job.GetId(), Wait: true})
	}})
	r.Allow("400")
	client := cronv1connect.NewCronServiceClient(r.Conn)
	r.Until("the unread result beside the inbox", `[...document.querySelectorAll('.page:not([hidden]) .views > .tabs button')].some(b => b.innerText.replace(/\s+/g, '') === 'Inbox1')`)
	r.Press("Escape")
	r.Visit("schedules?tab=inbox")
	r.Until("the result", onPage(".spoken")+`?.innerText === 'Nothing is on today.'`)
	r.Shot("inbox")
	r.Press("m")
	r.Eventually("it read", func() bool { return ask(r, client.Inbox, &cronv1.InboxRequest{}).GetUnread() == 0 })
	r.Until("the state", onPage(".srv .st")+`.innerText === 'read'`)

	r.Visit("schedules?tab=ideas")
	r.Until("the ideas", `document.querySelectorAll('.page:not([hidden]) .idea').length > 1`)
	r.Shot("ideas")
	n := len(ask(r, client.Suggestions, &cronv1.SuggestionsRequest{}).GetSuggestions())
	r.Reach("Not for me")
	r.Press("Enter")
	r.Eventually("one idea less", func() bool {
		return len(ask(r, client.Suggestions, &cronv1.SuggestionsRequest{}).GetSuggestions()) == n-1
	})
	r.Reach("Schedule it")
	r.Press("Enter")
	r.Eventually("its schedule", func() bool { return len(schedules(r)) == 2 })
	r.Until("it on the page", `!location.search.includes('ideas') && `+onPage(".dh h2"))

	r.Reach("New schedule")
	r.ReachBack("More")
	r.Press("Enter")
	r.Until("the menu", `document.activeElement.innerText === 'Start from a template'`)
	r.Press("Enter")
	r.Until("the templates", inDialog+`?.querySelectorAll('select option').length > 3`)
	r.Reach("Template")
	r.Type("Weekly review")
	r.Until("its blanks", inDialog+`?.querySelectorAll('form .f').length > 2`)
	r.Shot("template")
	r.Reach("Create it")
	r.Press("Enter")
	r.Eventually("the third schedule", func() bool { return len(schedules(r)) == 3 })
	r.Until("no dialog", `!`+inDialog)
	r.Reach("New schedule")
	r.ReachBack("More")
	r.Press("Enter")
	r.Until("the menu", `document.activeElement.innerText === 'Start from a template'`)
	r.Press("ArrowDown", "ArrowDown", "ArrowDown", "Enter")
	r.See("There is no idea you have not seen.")
	r.Reach("New schedule")
	r.ReachBack("More")
	r.Press("Enter")
	r.Until("the menu", `document.activeElement.innerText === 'Start from a template'`)
	r.Press("ArrowDown", "Enter")
	r.Until("the scheduler", inDialog+`?.querySelector('.kv')?.innerText.includes('Next')`)
	r.Shot("scheduler")
}

// Both kinds of browser read every page of the place, and change it.
func TestBothBrowsersWork(t *testing.T) {
	for name, o := range map[string]options{"link": {}, "password": {Door: true}} {
		t.Run(name, func(t *testing.T) {
			m := newModel(t)
			o.Path, o.Prepare = "schedules", func(r *rig) { m.Connect(t, r.Conn) }
			r := open(t, o)
			if o.Door {
				r.Allow("401")
				r.Until("the door", `document.activeElement?.id === 'door-password'`)
				r.Type(password(r))
				r.Press("Enter")
			}
			for _, path := range []string{"runs", "runs?tab=deliveries", "runs?tab=places", "runs?tab=record", "runs?tab=settings", "loops", "webhooks", "webhooks?tab=calls", "batches", "batches?tab=data", "schedules?tab=inbox", "schedules?tab=ideas", "schedules"} {
				r.Visit(path)
				r.Until(path, `location.pathname + location.search === '/webapp/`+path+`' && !`+onPage(".skel")+` && !`+onPage(".broken"))
			}
			// Each write of the place's services that both may make, sent as the pages send it, with how long it took.
			r.Allow("400")
			for _, step := range []struct{ what, module, call, want string }{
				{"Save", "plugins_cron", `CronService.Save({ changes: { name: 'both', prompt: 'Hello', schedule: 'every 5h' } })`, "ok"},
				{"Run", "plugins_cron", `CronService.Run({ id: 'both' })`, "ok"},
				{"Pause", "plugins_cron", `CronService.Pause({ id: 'both' })`, "ok"},
				{"Remove", "plugins_cron", `CronService.Remove({ id: 'both' })`, "ok"},
				{"Save", "plugins_webhooks", `WebhooksService.Save({ hook: { name: 'both' } })`, "ok"},
				{"Rotate", "plugins_webhooks", `WebhooksService.Rotate({ name: 'both' })`, "ok"},
				{"Remove", "plugins_webhooks", `WebhooksService.Remove({ name: 'both' })`, "ok"},
				{"Start", "plugins_batch", `BatchService.Start({ options: { dataset: '/nowhere.jsonl' } })`, "invalid_argument"},
			} {
				service, _, _ := strings.Cut(step.call, ".")
				var got string
				began := time.Now()
				r.Eval(`(async () => { const { send } = await import('/webapp/js/link/call.js'); const { `+service+` } = await import('/webapp/js/gen/`+step.module+`.js'); return send(`+step.call+`).then(() => 'ok', (e) => e.code) })()`, &got)
				t.Logf("%s.%s: %s after %s", service, step.what, got, time.Since(began).Round(time.Millisecond))
				if got != step.want {
					t.Errorf("%s.%s answered %s, want %s.", service, step.what, got, step.want)
				}
			}
		})
	}
}

// A batch from a file on this computer belongs to the profile the person saw when they sent the form, also when the window moves to another one
// while the browser still reads the file.
func TestBatchStaysWithItsProfile(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "batches", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.See("No batch yet")
	r.Press("Escape")
	r.Eval(`Promise.all(['link/call', 'gen/profile'].map(m => import('/webapp/js/' + m + '.js'))).then(([{ send }, { ProfileService }]) => send(ProfileService.Create({ name: 'work' })))`, nil)
	r.watchCalls()
	// Reading the file waits until the test lets it go on.
	r.Eval(`(() => { const read = File.prototype.text; window.reads = 0; File.prototype.text = async function () { window.reads++; await new Promise((go) => { window.finish = go }); return read.call(this) } })()`, nil)
	r.Press("n")
	r.Until("the form", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'File'`)
	r.ReachBack("A file on the server")
	r.Press("ArrowRight", "Space")
	r.Until("the file of this computer", inDialog+`?.querySelector('input[type=file]')`)
	r.Eval(`(() => { const field = `+inDialog+`.querySelector('input[type=file]'), given = new DataTransfer(); given.items.add(new File(['{"prompt": "What is a rune?"}\n'], 'held.jsonl')); field.files = given.files; field.dispatchEvent(new Event('change', { bubbles: true })) })()`, nil)
	r.Reach("Start it")
	r.Eval(`window.sent = []`, nil)
	r.Press("Enter")
	r.Until("the file being read", `window.reads === 1 && window.finish`)
	r.moves("work")
	r.Eval(`window.finish()`, nil)
	jobs := func(profile string) []*runnerv1.Job {
		return ask(r, runnerv1connect.NewRunnerServiceClient(r.Conn).Jobs, &runnerv1.JobsRequest{Owner: "batches", Profile: profile}).GetJobs()
	}
	r.Eventually("the batch in the profile it was started in", func() bool { all := jobs("default"); return len(all) == 1 && all[0].GetId() == "held" })
	if all := jobs("work"); len(all) != 0 {
		t.Errorf("The profile the window moved to has %d batches.", len(all))
	}
	var sent []string
	r.Eval(`window.sent.filter((call) => /^(Where|Write|Start) /.test(call))`, &sent)
	if got := strings.Join(sent, ", "); got != "Where default, Write default, Start default" {
		t.Errorf("The page sent %s.", got)
	}
	r.Until("the window where the person went", `location.pathname === '/webapp/batches'`)
}
