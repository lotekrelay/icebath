package automations_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	batchv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1/batchv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	trajectoriesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1/trajectoriesv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

func batchState(t *testing.T, conn link.Conn) string {
	t.Helper()
	all, err := runnerv1connect.NewRunnerServiceClient(conn).Jobs(background(t), &runnerv1.JobsRequest{Owner: "batches"})
	if len(must(t, all, err).GetJobs()) == 0 {
		return ""
	}
	return all.GetJobs()[0].GetState()
}

// words is a tokenizer that knows two words.
const words = `{"added_tokens":[{"id":0,"content":"<unk>","special":true}],"pre_tokenizer":{"type":"Whitespace"},"model":{"type":"WordLevel","vocab":{"<unk>":0,"hello":1,"world":2},"unk_token":"<unk>"}}`

// tokenizer writes a small tokenizer and returns its folder, since the ones of models come from outside.
func tokenizer(t *testing.T) string {
	t.Helper()
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "tokenizer.json"), []byte(words), 0o600); err != nil {
		t.Fatal(err)
	}
	return folder
}

// TestBatchIsFollowedStoppedAndResumed starts a batch from the server's options, pauses it halfway, goes on and reads what it made.
func TestBatchIsFollowedStoppedAndResumed(t *testing.T) {
	for name, o := range looks {
		t.Run(name, func(t *testing.T) {
			model, hold := harness.NewModel(t), make(chan struct{})
			model.On("SECOND", harness.Say{Text: "Good day.", Until: hold})
			data, saved := filepath.Join(t.TempDir(), "greetings.jsonl"), filepath.Join(t.TempDir(), "saved")
			if err := os.WriteFile(data, []byte("{\"prompt\":\"FIRST\"}\n{\"prompt\":\"SECOND\"}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			o.Prepare = func(_ string, conn link.Conn) {
				model.Connect(t, conn)
				set(t, conn, "batch.num_workers", "1")
				set(t, conn, "batch.require_reasoning", "false")
			}
			r := start(t, o)
			r.Go("Batches")
			r.See("No batch yet")
			r.Keys("n")
			r.See("Dataset")
			r.Until("the field", func() bool { return r.Focus() == "textbox Dataset" })
			r.Type(data + ".missing")
			press(r, "Start it")
			r.See("Start it")
			r.Until("the refusal", func() bool {
				return strings.Contains(strings.ToLower(r.Text()), "no such file") || strings.Contains(r.Text(), "not found") || strings.Contains(r.Text(), ".missing")
			})
			r.Shot("batch-refused-" + name)
			if batchState(t, r.Conn) != "" {
				t.Fatal("The server started a batch without its dataset.")
			}
			again(r, "Dataset", data)
			r.Shot("batch-form-" + name)
			press(r, "Start it")
			r.Until("the batch to run", func() bool { return batchState(t, r.Conn) == "running" })
			opened(r, name, "Batches", "Its rows")
			r.See("running 50%")
			r.See("1 of 2 rows")
			r.Shot("batch-running-" + name)
			r.Keys("x")
			r.Until("the batch to stop", func() bool { return batchState(t, r.Conn) == "stopped" })
			r.See("Stopped by user.") // The path of the dataset has the name of this test in it, and with it the word of the button.
			r.Shot("batch-stopped-" + name)
			close(hold)
			r.Keys("u")
			r.Until("the batch to end", func() bool { return batchState(t, r.Conn) == "done" })
			r.See("done")
			r.Keys("v")
			r.See("Rows of ")
			on(r, "Rows")
			r.Keys("end")
			if name == "small" {
				r.Keys("enter")
				r.See("Tool calls")
				r.Keys("tab", "end")
			}
			r.See("Good day.")
			r.Shot("batch-rows-" + name)
			r.Until("the dialog to close", func() bool { r.Keys("esc"); return !r.Shows("Rows of ") })
			got, err := batchv1connect.NewBatchServiceClient(r.Conn).Rows(background(t), &batchv1.RowsRequest{Name: "greetings", State: "done"})
			if must(t, got, err).GetTotal() != 2 {
				t.Fatalf("The server has %d rows that are done.", got.GetTotal())
			}
			r.Go("Batches")
			r.Keys("2")
			on(r, "Training data")
			r.See("From batches")
			r.Shot("training-" + name)
			r.Keys("c")
			r.See("Tokens for each")
			fill(r, "Tokenizer", tokenizer(t))
			r.TabTo("checkbox", "Only count, and write nothing")
			r.Keys("space")
			r.Shot("compress-form-" + name)
			press(r, "Compress")
			r.Until("the compression", func() bool {
				all, err := runnerv1connect.NewRunnerServiceClient(r.Conn).Jobs(background(t), &runnerv1.JobsRequest{Owner: "trajectories"})
				return len(must(t, all, err).GetJobs()) == 1
			})
			r.See("Compressions")
			r.Shot("compression-" + name)
			r.Keys("e")
			r.See("Only those with")
			fill(r, "Folder on this computer", saved)
			press(r, "Export")
			r.Until("the export to end", func() bool {
				return r.Shows("saved on this computer") || r.Shows("nothing to save") || r.Shows("No sessions")
			})
			r.Shot("export-" + name)
		})
	}
}

// TestSavingConversationsAsks turns the saving of conversations on, which says first what it keeps, and off.
func TestSavingConversationsAsks(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	saving := func() bool {
		got, err := trajectoriesv1connect.NewTrajectoriesServiceClient(r.Conn).Files(background(t), &trajectoriesv1.FilesRequest{})
		return must(t, got, err).GetSaving()
	}
	r.Go("Batches")
	r.See("No batch yet")
	r.Keys("2")
	r.See("No training data yet")
	r.Shot("training-empty-small")
	r.Keys("t")
	r.See("Keep every conversation as training data?")
	r.Keys("n")
	r.Gone("Keep every conversation as training data?")
	if saving() {
		t.Fatal("The server saves conversations although the person said no.")
	}
	r.Keys("t")
	r.See("Keep every conversation as training data?")
	r.Keys("y")
	r.Until("saving", saving)
	r.See("Stop saving")
	r.Keys("t")
	r.Until("no saving", func() bool { return !saving() })
}

// TestSendingAFileAsksWhatThePlaceNeeds opens the upload of a file and stops before anything leaves this computer: the places are outside.
func TestSendingAFileAsksWhatThePlaceNeeds(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		done, err := trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Save(background(t), &trajectoriesv1.SaveRequest{On: true})
		must(t, done, err)
		talk(t, conn, "Remember this")
	}})
	r.Go("Batches")
	r.Keys("2")
	on(r, "Training data")
	r.See("From conversations")
	r.Keys("s")
	r.See("The file leaves this server.")
	r.Shot("send-form")
	press(r, "Send it")
	r.See("The file leaves this server.")
	if strings.Contains(r.Text(), "Sent") {
		t.Error("The form says that a file was sent without what the place needs.")
	}
}
