package runs

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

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

// window is a client with an open view.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

var (
	wide  = style.Size{W: 110, H: 34}
	small = style.Size{W: 80, H: 24}
)

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	env.Home()
	env.Open(view, arg)
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// see waits until a text is on the screen, and advances the view's clock while it waits.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is no longer on the screen.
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

// print logs the screen.
func (w window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// press clicks the last button with a label. If a dialog is open, that is the dialog's button. It first waits for the toasts to disappear,
// because they could cover the button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types text into the field with the given label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
	w.Type(text)
}

// folder returns the default profile's folder on the server.
func folder(t *testing.T, env *kit.Env) string {
	t.Helper()
	answer, err := profilev1connect.NewProfileServiceClient(env.Conn()).List(context.Background(), &profilev1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range answer.GetProfiles() {
		if p.GetName() == env.Profile() {
			return p.GetPath()
		}
	}
	t.Fatalf("there is no profile %q", env.Profile())
	return ""
}

// keep writes a file for the server to read.
func keep(t *testing.T, content string, path ...string) string {
	t.Helper()
	name := filepath.Join(path...)
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// schedule saves a scheduled job with a delivery address and starts it, which creates an unattended run.
func schedule(t *testing.T, env *kit.Env, name, deliver string, wait bool) string {
	t.Helper()
	client := cronv1connect.NewCronServiceClient(env.Conn())
	saved, err := client.Save(context.Background(), &cronv1.SaveRequest{Changes: &cronv1.Changes{
		Name: &name, Prompt: proto.String("Say what is new."), Schedule: proto.String("every 2h"), Deliver: &deliver,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Run(context.Background(), &cronv1.RunRequest{Id: saved.GetJob().GetId(), Wait: wait}); err != nil {
		t.Fatal(err)
	}
	return saved.GetJob().GetId()
}

func TestRuns(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, func(kittest.Asked) kittest.Reply {
		return kittest.Reply{Text: strings.Repeat("Nothing is new. ", 400), Pause: 100 * time.Millisecond}
	})
	w := open(t, env, "runs", "", wide)
	w.see("There are no active or recent unattended runs")
	w.print()

	// An active run is stopped with a reason, and its page then shows the reason.
	schedule(t, env, "Morning news", "notice", false)
	w.see("Morning news")
	w.see("Running")
	w.print()
	w.Press("x")
	w.see("The reason is saved")
	w.Type("It takes too long")
	w.press("Stop the run")
	w.gone("The reason is saved")
	w.see("Stopped")
	w.Press("enter")
	w.see("Overview")
	w.see("It takes too long")
	w.print()
	w.tab("Attempts")
	w.see("It takes too long")
	w.print()
	w.tab("Deliveries")
	w.see("Shown: All states")
}

func TestHistory(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, nil)
	job := schedule(t, env, "Digest", "notice", true)
	w := open(t, env, "runs", "history", wide)
	w.see("Digest")
	w.see("Delivery to notice")
	w.print()
	w.Press("enter")
	w.see("Picked up")
	w.print()
	w.Press("s")
	w.see("Only started by cron, from the origin " + job)
	w.see("Messages")
	w.print()
	w.Press("i")
	w.see("Picked up")
	w.Press("g")
	w.see("Overview")
	w.see("Hello from the model.")
	w.print()
	w.Unmount()

	// The filter hides entries that do not match.
	w = open(t, env, "runs", "history", wide)
	w.see("Digest")
	w.Press("f")
	w.see("Filter the history")
	w.write("Origin", "another")
	w.Press("enter")
	w.see("from the origin another")
	w.see("The history has no matching run")
	w.print()
	w.Press("c")
	w.see("Digest")

	// The prompt finds the run behind a chat.
	runs, err := runner(env).Runs(context.Background(), &runnerv1.RunsRequest{})
	if err != nil || len(runs.GetRuns()) != 1 {
		t.Fatalf("there are %d runs with a chat, want 1: %v", len(runs.GetRuns()), err)
	}
	w.Act(func() { env.SetSession(kit.Session{ID: runs.GetRuns()[0].GetSession().GetId()}) })
	w.Press("w")
	w.see("The default is the open chat's session")
	w.press("Find")
	w.see("Picked up")
	w.see(runs.GetRuns()[0].GetSession().GetId())
	w.Unmount()

	w = open(t, env, "runs", "chats", wide)
	w.see("Digest")
	opened := ""
	env.Bind(kit.Hooks{OpenSession: func(id, _ string) { opened = id }})
	w.Press("o")
	if opened != runs.GetRuns()[0].GetSession().GetId() {
		t.Fatalf("the chat %q was opened", opened)
	}
}

func TestDeliveries(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, nil)
	// A file cannot be inside another file, so the delivery fails and waits for its next try.
	blocked := keep(t, "in the way", t.TempDir(), "taken")
	schedule(t, env, "Digest", "file:"+filepath.Join(blocked, "digest.md"), false)
	w := open(t, env, "runs", "deliveries", wide)
	w.see("Digest")
	w.see("Waiting")
	w.print()
	w.Press("enter")
	w.see("Sending it again never delivers it twice")
	w.print()
	w.Press("esc")
	w.gone("Sending it again never delivers it twice")
	w.Press("d")
	w.see("Drop this delivery")
	w.Press("y")
	w.see("Failed")
	w.see("Dropped by user")
	w.print()

	w.Press("f")
	w.see("Filter the deliveries")
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.see("Shown: Not arrived")

	// Without the blocking file, sending the result again delivers it.
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	w.Press("s")
	w.see("There are no matching deliveries")
	w.Press("f")
	w.see("Filter the deliveries")
	w.Press("down")
	w.Press("enter")
	w.see("Delivered")
	w.print()
	w.Press("g")
	w.see("Overview")
	w.print()
	if _, err := os.Stat(filepath.Join(blocked, "digest.md")); err != nil {
		t.Fatal(err)
	}
}

func TestTargets(t *testing.T) {
	env := kittest.Start(t, Views()...)
	marked := time.Now().Add(-time.Hour).Format(time.RFC3339)
	keep(t, `{"telegram:12345": {"key": "telegram:12345", "kind": "telegram", "chat": "12345", "address": "telegram:12345",
		"why": "The bot was blocked.", "marked": "`+marked+`"}}`, folder(t, env), "runs", "dead_targets.json")
	for _, size := range []style.Size{wide, small} {
		w := open(t, env, "runs", "targets", size)
		w.see("Webhook")
		w.write("Addresses to check", "notice, nowhere:1")
		w.see("Results can go to")
		w.print()
		w.press("Choose")
		w.see("Every home chat")
		w.print()
		w.Press("esc")
		w.gone("Every home chat")
		w.Unmount()
	}
	w := open(t, env, "runs", "gone", wide)
	w.see("The bot was blocked")
	w.print()
	w.Press("a")
	w.see("The address for a destination")
	w.Type("notice")
	w.press("Revive")
	w.see("No gone delivery destination matches")
	w.Press("esc")
	w.gone("The address for a destination")
	w.Press("v")
	w.see("No destination is marked as gone")
}

func TestBatch(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, nil)
	var rows strings.Builder
	for i := range 3 {
		fmt.Fprintf(&rows, "{\"prompt\": \"Question %d\"}\n", i+1)
	}
	dataset := keep(t, rows.String(), t.TempDir(), "questions.jsonl")
	w := open(t, env, "batch", "", wide)
	w.see("There are no batches")
	w.print()

	// The form reports a missing dataset and an invalid number.
	w.Press("a")
	w.see("Rows to run")
	w.Press("ctrl+s")
	w.see("Choose the dataset first")
	w.write("Dataset", dataset)
	w.write("Name", "trial")
	w.print()
	w.tab("Limits")
	w.write("Workers", "many")
	w.Press("ctrl+s")
	w.see("enter a whole number")
	for range len("many") {
		w.Press("backspace")
	}
	w.Type("1")
	w.print()
	w.tab("Model")
	w.print()
	w.tab("Tools")
	w.see("Distribution")
	w.print()
	w.tab("Trajectories")
	w.see("Require reasoning")
	w.print()
	w.Press("ctrl+s")
	w.see("Overview")
	w.see("Discarded")
	w.see("3 of 3 rows")
	w.print()
	w.tab("Rows")
	w.see("Question 3")
	w.print()
	w.Press("f")
	w.see("Filter the rows")
	w.Press("esc")
	w.gone("Filter the rows")
	w.tab("Statistics")
	w.see("Replies")
	w.print()
	w.tab("Log")
	w.see("Starting batch trial")
	w.print()
	w.Unmount()

	w = open(t, env, "batch", "rows trial discarded", wide)
	w.see("in the state Discarded")
	w.see("Question 1")
	w.Press("enter")
	w.see("Tool calls")
	w.print()
	w.Unmount()

	// The same batch is also in the list of all background jobs.
	w = open(t, env, "runs", "jobs", wide)
	w.see("trial")
	w.see("Batches")
	w.print()
	w.Press("enter")
	w.see("Removing it deletes")
	w.print()
	w.Press("v")
	w.see("Statistics")
	w.Unmount()

	w = open(t, env, "runs", "job trial", wide)
	w.see("Removing it deletes")
	w.Press("d")
	w.see("This also deletes its output files")
	w.print()
	w.Press("y")
	w.see("There are no background jobs")
}

func TestPauseBatch(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, func(kittest.Asked) kittest.Reply {
		return kittest.Reply{Text: strings.Repeat("A long answer. ", 400), Pause: 100 * time.Millisecond}
	})
	dataset := keep(t, "{\"prompt\": \"One\"}\n{\"prompt\": \"Two\"}\n", t.TempDir(), "slow.jsonl")
	w := open(t, env, "batch", "start "+dataset+" slow", small)
	w.see("slow.jsonl")
	w.print()
	w.Press("ctrl+s")
	w.see("Overview")
	w.see("Running")
	w.print()
	w.Unmount()

	w = open(t, env, "runs", "jobs batches", small)
	w.see("Only jobs from the Batches service")
	w.see("Pause")
	w.print()
	w.Press("enter")
	w.see("Running rows")
	w.Press("p")
	w.see("Resume")
	w.Press("u")
	w.see("Pause")
	w.Press("p")
	w.see("Resume")
	w.print()
}

func TestDistributions(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "batch", "distributions", wide)
	w.see("(default)")
	w.print()
	w.Press("a")
	w.see("Start")
	w.tab("Tools")
	w.see("Distribution")
	w.print()
}

func TestTeams(t *testing.T) {
	env := kittest.Start(t, Views()...)
	now := time.Now().UTC()
	jobs := map[string]any{
		"job-done": map[string]any{
			"id": "job-done", "event": "a", "status": "completed", "tries": 1, "created": now, "updated": now, "strategy": "transcript_first",
			"meeting":   map[string]any{"id": "meeting-1", "subject": "Planning", "participants": []string{"Ada", "Ben"}},
			"summary":   map[string]any{"title": "Planning the release", "summary": "The release is on Friday."},
			"delivered": map[string]string{"notice": "delivered"},
		},
		"job-failed": map[string]any{
			"id": "job-failed", "event": "b", "status": "failed", "tries": 3, "created": now, "updated": now.Add(-time.Minute),
			"meeting": map[string]any{"id": "meeting-2", "subject": "Retrospective"}, "error": "There was no transcript.",
		},
	}
	content, err := json.Marshal(map[string]any{"jobs": jobs, "sinks": map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	keep(t, string(content), folder(t, env), "teams_pipeline", "state.json")

	for _, size := range []style.Size{wide, small} {
		w := open(t, env, "teams-pipeline", "", size)
		w.see("Turn them on in the settings")
		w.see("Planning the release")
		w.print()
		w.Press("v")
		w.see("Teams meeting summaries are disabled")
		w.Press("esc")
		w.gone("Teams meeting summaries are disabled")
		w.tab("Meetings")
		w.see("There was no")
		w.print()
		w.tab("Subscriptions")
		w.see("There are no subscriptions")
		w.print()
		w.Unmount()
	}

	w := open(t, env, "teams-pipeline", "jobs failed", wide)
	w.see("Retrospective")
	w.gone("Planning the release")
	w.Press("c")
	w.see("Planning the release")
	w.Press("up")
	w.Press("enter")
	w.see("The release is on Friday")
	w.see("Ada, Ben")
	w.print()
	w.Unmount()

	// Without an app registration, a retry fails and shows the missing settings.
	w = open(t, env, "teams-pipeline", "run", wide)
	w.see("Retrospective")
	w.Press("t")
	w.see("The latest failed meeting")
	w.print()
	w.Press("down")
	w.Press("enter")
	w.see("Failed after")
	w.print()
	w.press("Close")

	// A requested meeting appears in the list.
	w.Press("a")
	w.see("A Teams meeting ID or join link")
	w.Type("meeting-3")
	w.press("Summarize")
	w.see("Meeting queued")
	w.Press("esc")
	w.see("meeting-3")
	w.Unmount()

	w = open(t, env, "teams-pipeline", "job", wide)
	w.see("The release is on Friday")
	w.Unmount()

	keep(t, `{"subscriptions": {"sub-1": {"id": "sub-1", "owner": "teams_pipeline:transcripts", "resource": "communications/transcripts",
		"change": "created", "status": "active", "expires": "`+now.Add(48*time.Hour).Format(time.RFC3339)+`"}}}`,
		folder(t, env), "msgraph", "subscriptions.json")
	w = open(t, env, "teams-pipeline", "subscriptions", wide)
	w.see("communications/transcripts")
	w.see("Active")
	w.Press("n")
	w.see("How many hours to keep it from now")
	w.Type("soon")
	w.press("Renew")
	w.see("Enter a whole number of hours")
	w.Press("esc")
	w.gone("How many hours to keep it from now")
	w.Press("d")
	w.see("End the subscription to communications/transcripts?")
	w.print()
}

func TestArguments(t *testing.T) {
	env := kittest.Start(t, Views()...)
	for arg, want := range map[string]string{
		"@default list":       "Showing the profile default",
		"stop nothing at all": "The run nothing is not in the recent list",
		"pause nothing":       "This could not be loaded",
		"deliveries run-1":    "Deliveries for run run-1",
		"revive telegram:1":   "No destination is marked as gone",
		"check notice":        "Results can go to",
	} {
		w := open(t, env, "runs", arg, small)
		w.see(want)
		w.Unmount()
	}
	w := open(t, env, "batch", "show nothing", small)
	w.see("This could not be loaded")
}

func TestParse(t *testing.T) {
	for arg, want := range map[string]place{
		"":                          {Tab: tabRuns},
		"@work jobs local-models":   {Profile: "work", Tab: tabJobs, Ref: "local-models"},
		"stop run-1 It is too slow": {Page: pageRun, Tab: tabRuns, Ref: "run-1", Rest: "It is too slow"},
		"remove job-1":              {Page: pageJob, Tab: tabJobs, Ref: "job-1"},
		"resend d-1":                {Tab: tabDeliveries, Rest: "d-1"},
		"deliveries run-1":          {Tab: tabDeliveries, Ref: "run-1"},
		"revive telegram:1":         {Tab: tabGone, Ref: "telegram:1"},
		"run-1":                     {Page: pageRun, Tab: tabRuns, Ref: "run-1"},
	} {
		if got := parseRuns(arg); got != want {
			t.Errorf("parseRuns(%q) = %+v, want %+v", arg, got, want)
		}
	}
	for arg, want := range map[string]batchPlace{
		"":                              {Tab: tabBatches},
		"rows trial failed":             {Tab: tabRows, Name: "trial", State: "failed"},
		"continue trial":                {Tab: tabOverview, Name: "trial"},
		"start \"my data.jsonl\" trial": {Tab: tabBatches, Start: true, From: draft{Dataset: "my data.jsonl", Name: "trial"}},
	} {
		if got := parseBatch(arg); got != want {
			t.Errorf("parseBatch(%q) = %+v, want %+v", arg, got, want)
		}
	}
	for arg, want := range map[string]teamsPlace{
		"validate":                    {Tab: tabStatus},
		"jobs failed retry_scheduled": {Tab: tabMeetings, States: "failed,retry_scheduled"},
		"job":                         {Tab: tabMeetings, Meeting: true},
		"run meeting-1 force":         {Tab: tabMeetings, Meeting: true, ID: "meeting-1"},
		"run force":                   {Tab: tabMeetings},
		"maintain dry":                {Tab: tabSubscriptions},
	} {
		if got := parseTeams(arg); got != want {
			t.Errorf("parseTeams(%q) = %+v, want %+v", arg, got, want)
		}
	}
}

// TestOptions checks that a batch starts with the user's values, and with the settings for everything else.
func TestOptions(t *testing.T) {
	got, err := draft{Dataset: " a.jsonl ", Distribution: "default", Restricted: true, Toolsets: "web\n\n files", Retries: "0", Timeout: "1h 30m",
		Compress: switchOff}.options()
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case got.GetDataset() != "a.jsonl" || got.GetDistribution() != "" || strings.Join(got.GetToolsets(), ",") != "web,files":
		t.Errorf("the options are wrong: %s", kit.JSON(got))
	case got.Retries == nil || got.GetRowTimeout() != 5400 || got.Compress == nil || got.GetCompress() || got.RequireReasoning != nil:
		t.Errorf("the numbers are wrong: %s", kit.JSON(got))
	}
	for _, wrong := range []draft{{}, {Dataset: "a", Workers: "-1"}, {Dataset: "a", Timeout: "soon"}, {Dataset: "a", Retries: "x"}} {
		if _, err := wrong.options(); err == nil {
			t.Errorf("%+v was accepted", wrong)
		}
	}
}
