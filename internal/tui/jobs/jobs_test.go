package jobs_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	batchv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1/batchv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/jobs"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

// begin is a page that starts work and shows it where it was started, as the package comment says.
type begin struct {
	name string
	call func(ctx context.Context, conn link.Conn) (*runnerv1.Job, error)
}

var starter = component.New(func(c *state.Ctx, b begin) element.Node {
	started, keep := state.UseState(c, jobs.Ref{})
	act := link.Do(c, link.Act[struct{}]{Name: b.name, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		job, err := b.call(ctx, conn)
		keep(jobs.Of(job))
		return link.Outcome{}, err
	}})
	run := ui.Do(b.name, "g", act, struct{}{})
	ui.UseCommands(c, run)
	return ui.Page([]element.Node{ui.Button(run, false)}, jobs.Card(started))
})

func start(t *testing.T, o harness.Options, b begin) *harness.Rig {
	o.Places = []shell.Place{{ID: "work", Title: "Work", Letter: "w", Pages: []shell.Page{
		{ID: "card", Title: "Starter", View: func(shell.Visit) element.Node { return starter(b) }},
		{ID: "panel", Title: "All jobs", View: func(shell.Visit) element.Node {
			return jobs.Panel("", ui.Empty("No jobs", "Nothing runs.", ui.Can("Look again", "l", func() {})))
		}}}}}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func all(t *testing.T, conn link.Conn) []*runnerv1.Job {
	t.Helper()
	got, err := runnerv1connect.NewRunnerServiceClient(conn).Jobs(background(t), &runnerv1.JobsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetJobs()
}

func only(t *testing.T, conn link.Conn) *runnerv1.Job {
	t.Helper()
	if found := all(t, conn); len(found) == 1 {
		return found[0]
	}
	return nil
}

// batch starts a batch over prompts, one row after the other.
func batch(t *testing.T, prompts ...string) begin {
	return begin{"Start the batch", func(ctx context.Context, conn link.Conn) (*runnerv1.Job, error) {
		path := filepath.Join(t.TempDir(), "rows.jsonl")
		if err := os.WriteFile(path, []byte(`{"prompt":"`+strings.Join(prompts, "\"}\n{\"prompt\":\"")+"\"}\n"), 0o600); err != nil {
			return nil, err
		}
		done, err := batchv1connect.NewBatchServiceClient(conn).Start(ctx, &batchv1.StartRequest{Options: &batchv1.Options{Name: "greetings", Dataset: path,
			BatchSize: 1, Workers: 1, Restricted: true, Retries: new(int32(0)), RequireReasoning: new(false), Compress: new(false)}})
		return done.GetJob(), err
	}}
}

// studio stands in for LM Studio on loopback. A load waits until hold closes, and fails while broken is set.
type studio struct {
	hold   chan struct{}
	broken atomic.Bool
}

func (s *studio) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet:
		fmt.Fprint(w, `{"models":[{"type":"llm","key":"tiny","display_name":"Tiny","loaded_instances":[],"max_context_length":4096}]}`)
	case s.broken.Load():
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":{"message":"The model file is damaged."}}`)
	default:
		select {
		case <-s.hold:
			fmt.Fprint(w, `{"type":"llm","instance_id":"tiny","status":"loaded","load_time_seconds":1}`)
		case <-r.Context().Done():
		}
	}
}

// load starts a load in a stand-in for LM Studio, whose job does not keep what it did when it stops.
func load(t *testing.T) (*studio, begin) {
	s := &studio{hold: make(chan struct{})}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	t.Cleanup(server.CloseClientConnections)
	return s, begin{"Load the model", func(ctx context.Context, conn link.Conn) (*runnerv1.Job, error) {
		client := providerv1connect.NewProviderServiceClient(conn)
		connected, err := client.Connect(ctx, &providerv1.ConnectRequest{Spec: "lmstudio", BaseUrl: server.URL + "/v1", Fields: map[string]string{"api_key": "sk-test-0123456789"}})
		if err != nil {
			return nil, err
		}
		done, err := client.Load(ctx, &providerv1.LoadRequest{Provider: connected.GetProvider().GetName(), Model: "tiny"})
		return done.GetJob(), err
	}}
}

func reach(t *testing.T, r *harness.Rig, want string) {
	t.Helper()
	r.Until("the job to be "+want, func() bool { return only(t, r.Conn).GetState() == want })
}

func TestCardFollowsAJobToItsEnd(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			model, hold := harness.NewModel(t), make(chan struct{})
			model.On("SECOND", harness.Say{Text: "Good day.", Until: hold})
			o.Prepare = func(_ string, conn link.Conn) { model.Connect(t, conn) }
			r := start(t, o, batch(t, "FIRST", "SECOND"))
			r.Keys("g")
			r.See("greetings, running 50%")
			r.See("1 of 2 rows")
			r.Shot("card-running-" + name)
			close(hold)
			reach(t, r, "done")
			r.See("greetings, done")
			r.See("2 rows")
			if r.Shows("Pause") {
				t.Errorf("A job that ended can still be paused:\n%s", r.Text())
			}
			r.Shot("card-done-" + name)
		})
	}
}

// TestCardPausesAndGoesOn pauses a batch, which keeps its rows and so asks nothing, and follows it again once it runs on.
func TestCardPausesAndGoesOn(t *testing.T) {
	model, hold := harness.NewModel(t), make(chan struct{})
	model.On("SECOND", harness.Say{Text: "Good day.", Until: hold})
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { model.Connect(t, conn) }}, batch(t, "FIRST", "SECOND"))
	r.Keys("g")
	r.See("running 50%")
	r.TabTo("button", "Pause")
	r.Keys("enter")
	reach(t, r, "stopped")
	r.See("greetings, stopped")
	r.See("Stopped by user.")
	r.Shot("card-stopped-small")
	r.Keys("u")
	reach(t, r, "running")
	r.See("greetings, running")
	close(hold)
	reach(t, r, "done")
	r.See("greetings, done")

	// Another client that removes it leaves a card that says so.
	job := only(t, r.Conn)
	if _, err := runnerv1connect.NewRunnerServiceClient(r.Conn).RemoveJob(background(t), &runnerv1.RemoveJobRequest{Owner: job.GetOwner(), Id: job.GetId()}); err != nil {
		t.Fatal(err)
	}
	r.See("greetings is no longer among the jobs of this server.")
	if r.Shows("Remove") {
		t.Errorf("A job that is gone can still be removed:\n%s", r.Text())
	}
}

// TestPanelRemovesAJob drives the list by keyboard alone. The removal names what it deletes.
func TestPanelRemovesAJob(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			model := harness.NewModel(t)
			o.Prepare = func(_ string, conn link.Conn) {
				model.Connect(t, conn)
				if _, err := batch(t, "FIRST").call(background(t), conn); err != nil {
					t.Fatal(err)
				}
			}
			r := start(t, o, begin{})
			reach(t, r, "done")
			r.Go("All jobs")
			r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Jobs" })
			r.See("done")
			r.Shot("panel-" + name)
			if name == "small" {
				r.Keys("enter")
				r.See("Rows completed")
				r.Shot("panel-small-detail")
			}
			r.Keys("d")
			r.See("Removing it also deletes its output files and its rows' sessions.")
			r.Shot("panel-question-" + name)
			r.Keys("enter") // The answer starts on Cancel.
			r.Gone("Removing it also deletes")
			if only(t, r.Conn) == nil {
				t.Fatal("The job was removed although the person said no.")
			}
			r.Keys("d")
			r.See("Removing it also deletes")
			r.Keys("y")
			r.Until("the job to go", func() bool { return len(all(t, r.Conn)) == 0 })
			r.See("No jobs")
		})
	}
}

// TestFirstJobGetsTheKeyboard waits on the empty list while another client starts a job.
func TestFirstJobGetsTheKeyboard(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { model.Connect(t, conn) }}, begin{})
	r.Go("All jobs")
	r.See("No jobs")
	if _, err := batch(t, "FIRST").call(background(t), r.Conn); err != nil {
		t.Fatal(err)
	}
	r.See("greetings")
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Jobs" })
}

// TestStoppingWhatKeepsNothingAsks stops a load, which starts from nothing when it runs again.
func TestStoppingWhatKeepsNothingAsks(t *testing.T) {
	s, b := load(t)
	r := start(t, harness.Options{}, b)
	r.Keys("g")
	r.See("tiny, running")
	r.Keys("x")
	r.See("This job does not keep what it did so far.")
	r.Shot("stop-question")
	r.Keys("n")
	r.Gone("This job does not keep")
	if got := only(t, r.Conn).GetState(); got != "running" {
		t.Fatalf("The job is %s although the person said no.", got)
	}
	r.Keys("x")
	r.See("This job does not keep")
	r.Keys("y")
	reach(t, r, "stopped")
	r.See("tiny, stopped")
	r.Keys("u")
	r.See("tiny, running")

	// Removing it while it runs says that it stops first.
	r.Keys("d")
	r.See("The job is running and stops first. What it made stays.")
	r.Keys("n")
	r.Gone("stops first")
	close(s.hold)
	reach(t, r, "done")
	r.See("tiny is loaded in LM Studio.")
}

func TestFailedJobSaysWhyAndRunsAgain(t *testing.T) {
	s, b := load(t)
	s.broken.Store(true)
	r := start(t, harness.Options{}, b)
	r.Keys("g")
	reach(t, r, "failed")
	r.See("tiny, failed")
	why := only(t, r.Conn).GetError()
	if why == "" {
		t.Fatal("The server does not say why the job failed.")
	}
	r.See(why[:min(len(why), 40)])
	r.Shot("card-failed")
	r.Go("All jobs")
	r.See("failed")
	r.Shot("panel-failed")
	s.broken.Store(false)
	close(s.hold)
	r.Keys("u")
	reach(t, r, "done")
	r.See("is loaded in LM Studio.")
}

// TestJobTheServerLost shows a job the server does not hold, as after a restart that forgot it.
func TestJobTheServerLost(t *testing.T) {
	r := start(t, harness.Options{}, begin{"Follow it", func(context.Context, link.Conn) (*runnerv1.Job, error) {
		return &runnerv1.Job{Owner: "lmstudio", Id: "forgotten"}, nil
	}})
	r.Keys("g")
	r.See("Try again")
	if r.Shows("Loading") {
		t.Errorf("A job that is lost still loads:\n%s", r.Text())
	}
	r.Shot("card-lost")
	t.Log(r.Text())
}
