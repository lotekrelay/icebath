package storage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	trajectoriesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// vocabulary is a tokenizer with a two-word vocabulary.
const vocabulary = `{"added_tokens":[{"id":0,"content":"<unk>","special":true}],"pre_tokenizer":{"type":"Whitespace"},` +
	`"model":{"type":"WordLevel","vocab":{"<unk>":0,"hello":1,"world":2},"unk_token":"<unk>"}}`

// reply sends a message, waits for the test model's answer and returns the session ID.
func reply(t *testing.T, env *kit.Env) string {
	t.Helper()
	id := ""
	_, err := env.Client.Run(context.Background(), &agentv1.RunRequest{Text: "Say hello.", Directory: t.TempDir()}, func(e *agentv1.RunEvent) {
		id = kit.Or(e.GetStarted().GetSessionId(), id)
	}, icebath.FollowOptions{})
	if err != nil || id == "" {
		t.Fatalf("the run in session %q ended with %v", id, err)
	}
	return id
}

func TestTrajectories(t *testing.T) {
	hub := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(hub.Close)
	t.Setenv("HF_ENDPOINT", hub.URL)
	env, home := start(t)
	w := open(t, env, "trajectory", "", wide)
	w.see("Replies are not saved as trajectories")
	w.print("No trajectories")
	w.Press("s")
	w.press("Yes")
	w.see("Every reply is saved as a trajectory in")

	read, err := trajectories(env).Files(context.Background(), &trajectoriesv1.FilesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	// The folder gets a file with two conversations, and the home folder gets a tokenizer.
	const conversation = `{"conversations":[{"from":"system","value":"hello"},{"from":"human","value":"hello world"},{"from":"gpt","value":"hello"}],"completed":true}` + "\n"
	tokenizer := filepath.Join(home, "tokenizer")
	for path, content := range map[string]string{
		filepath.Join(read.GetFolder(), "trajectory_samples.jsonl"): conversation + conversation, filepath.Join(tokenizer, "tokenizer.json"): vocabulary,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w.Press("r")
	w.see("Completed sessions")
	w.print("The files")
	w.Resize(narrow)
	w.print("The files in a small window")
	w.Resize(wide)
	w.Press("u")
	w.see("Write token")
	w.print("Where to upload")
	w.press("Upload")
	w.see("Fill in \"Write token\" first.")
	w.write("Write token", "hf_wrong")
	w.press("Upload")
	w.see("Failed after")
	w.print("An upload with a wrong token")
	w.press("Close")

	// Count how much a compression would save.
	w.Press("c")
	w.see("Only count")
	w.print("The compression options")
	w.press("Start")
	w.see("Specify a tokenizer")
	w.write("Tokenizer", tokenizer)
	w.flip("Only count")
	w.press("Start")
	w.see("Start options")
	w.see("Savings")
	w.print("A finished compression")
	w.back()
	w.see("2 of 2")
	w.print("The compressions")
	w.Resize(narrow)
	w.print("The compressions in a small window")
	w.Resize(wide)

	listed, err := trajectories(env).Files(context.Background(), &trajectoriesv1.FilesRequest{})
	if err != nil || len(listed.GetFiles()) != 1 {
		t.Fatalf("the files are %v: %v", listed.GetFiles(), err)
	}
	w.turn("trajectory", "jobs")
	w.see("2 of 2")
	w.Press("d")
	w.press("Yes")
	w.see("There are no compressions.")
	w.turn("trajectory", "show missing")
	w.see("There is no compression")
	w.turn("trajectory", "save off")
	w.see("Stop saving replies as trajectories?")
	w.press("Yes")
	w.see("Replies are not saved as trajectories")
}

// TestCompression stops a compression while the model writes a summary and then continues it.
func TestCompression(t *testing.T) {
	env, home := start(t)
	let := make(chan struct{})
	kittest.Model(t, env, func(kittest.Asked) kittest.Reply {
		<-let
		return kittest.Reply{Text: "[CONTEXT SUMMARY]: hello"}
	})
	free := sync.OnceFunc(func() { close(let) })
	t.Cleanup(free)
	turns := []string{`{"from":"system","value":"hello"}`}
	for range 12 {
		turns = append(turns, `{"from":"human","value":"hello world hello world"}`, `{"from":"gpt","value":"hello world hello world"}`)
	}
	input, tokenizer := filepath.Join(home, "long.jsonl"), filepath.Join(home, "tokenizer")
	for path, content := range map[string]string{
		input: `{"conversations":[` + strings.Join(turns, ",") + `],"completed":true}` + "\n", filepath.Join(tokenizer, "tokenizer.json"): vocabulary,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := open(t, env, "trajectory", "compress "+input+" --target 40 --summary 5 --tokenizer "+tokenizer, wide)
	w.see("Compress trajectories")
	w.press("Choose a model")
	w.see("model-b")
	w.Press("tab")
	w.Type("model-a")
	w.see("Use \"model-a\"")
	w.Press("down")
	w.Press("enter")
	w.Press("enter")
	w.see("fake:model-")
	w.press("Start")
	w.see("Running")
	w.print("A running compression")
	w.Press("x")
	w.press("Yes")
	w.see("Stopped")
	w.see("Continue")
	w.print("A stopped compression")
	free()
	w.Press("g")
	w.see("Savings")
	w.print("A continued compression")
	if _, err := os.Stat(filepath.Join(home, "long_compressed.jsonl")); err != nil {
		t.Fatal(err)
	}
}
