package models_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// engineName is the program the server starts for models on the computer. This test binary is that program when it runs under the name.
const engineName = "llama-server"

// TestMain runs the tests, or the stand-in for the engine when the server started this binary as one.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == engineName {
		runEngine(os.Args[1:])
		return
	}
	harness.Main(m)
}

// runEngine stands in for the engine: it lists the models of the presets file and holds which are in memory. It ends when the scratch folder
// of its test goes, so none outlives a test that failed.
func runEngine(args []string) {
	after := func(flag string) string {
		for i, arg := range args {
			if arg == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	if after("--port") == "" {
		fmt.Println("version: 9999 (test)")
		return
	}
	go func() {
		for {
			if _, err := os.Stat(after("--api-key-file")); err != nil {
				os.Exit(0)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}()
	var mu sync.Mutex
	since := map[string]time.Time{} // When the load of each model began.
	mux := http.NewServeMux()
	say := func(w http.ResponseWriter, value any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	}
	list := func(w http.ResponseWriter, _ *http.Request) {
		presets, _ := os.ReadFile(after("--models-preset"))
		all := []any{}
		mu.Lock()
		defer mu.Unlock()
		for line := range strings.Lines(string(presets)) {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "[") || line == "[*]" {
				continue
			}
			id, status := strings.Trim(line, "[]"), "unloaded"
			if began, on := since[id]; on {
				if status = "loaded"; time.Since(began) < time.Second {
					status = "loading"
				}
			}
			all = append(all, map[string]any{"id": id, "object": "model", "status": map[string]any{"value": status}})
		}
		say(w, map[string]any{"object": "list", "data": all})
	}
	named := func(do func(id string)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var asked struct{ Model string }
			_ = json.NewDecoder(r.Body).Decode(&asked)
			mu.Lock()
			defer mu.Unlock()
			do(asked.Model)
			say(w, map[string]bool{"success": true})
		}
	}
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { say(w, map[string]string{"status": "ok"}) })
	mux.HandleFunc("/models", list)
	mux.HandleFunc("/v1/models", list)
	mux.HandleFunc("/models/load", named(func(id string) { since[id] = time.Now() }))
	mux.HandleFunc("/models/unload", named(func(id string) { delete(since, id) }))
	mux.HandleFunc("/slots", func(w http.ResponseWriter, _ *http.Request) { say(w, []any{}) })
	mux.HandleFunc("/props", func(w http.ResponseWriter, _ *http.Request) {
		say(w, map[string]any{"default_generation_settings": map[string]int{"n_ctx": 8192}})
	})
	_ = http.ListenAndServe("127.0.0.1:"+after("--port"), mux)
}

// installEngine puts the stand-in where the server keeps the engine it installed, and a model file into the models folder.
func installEngine(t *testing.T, dir string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const entry = "llamacpp-cpu-test"
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	facts, err := json.Marshal(map[string]any{"schema": 1, "packages": map[string]any{"llamacpp-cpu": map[string]any{"entry": entry, "version": "b9999", "env": map[string]any{},
		"target": runtime.GOOS + "-" + arch, "artifacts": []string{"test"}, "digest": "test"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{filepath.Join(dir, "tools", entry), filepath.Join(dir, "models")} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(self, filepath.Join(dir, "tools", entry, engineName)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tools", "facts.json"), facts, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "models", "small-Q4_K_M.gguf"), append(header(), make([]byte, 1<<20)...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAModelOnTheComputerIsStartedLoadedAndStopped(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(dir string, _ link.Conn) { installEngine(t, dir) }})
	overview := func() *llamacppv1.OverviewResponse {
		got, err := llamacppv1connect.NewLocalModelsServiceClient(r.Conn).Overview(background(t), &llamacppv1.OverviewRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// inMemory reports whether the model is in memory and done loading.
	inMemory := func() bool {
		all := overview().GetLoaded()
		return len(all) == 1 && all[0].GetStatus() != "loading"
	}
	r.Go("On this computer")
	r.See("The model server is stopped")
	r.See("Small Model")
	r.Shot("local-stopped-small")
	can(r, "Start the server", "s")
	r.Until("the server to run", func() bool { return overview().GetServer().GetRunning() })
	r.See("with 0 of")
	r.Gone("Work") // The job that started the server stands above the model while it runs.
	if at := r.Focus(); at != "listbox Models on this computer" {
		t.Fatalf("The models should have the keyboard, not %s.", at)
	}
	r.Keys("enter")
	r.See("Largest context here")
	can(r, "Start and use it", "g")
	r.Until("the model in memory", inMemory)
	r.Until("the default on the server", func() bool { return overview().GetPrimary() == overview().GetModels()[0].GetId() })
	r.See("Unload it")
	r.Shot("local-loaded-small")
	can(r, "Unload it", "u")
	r.Until("the model to leave memory", func() bool { return len(overview().GetLoaded()) == 0 })
	can(r, "Load it", "l")
	r.Until("the model in memory again", inMemory)
	r.Keys("esc")
	can(r, "Restart it", "r")
	r.Until("the restart", func() bool {
		o := overview()
		return o.GetServer().GetRunning() && len(o.GetLoaded()) == 0 && !slices.ContainsFunc(o.GetJobs(), func(j *runnerv1.Job) bool { return j.GetState() == "running" })
	})
	r.See("with 0 of")
	can(r, "Stop the server", "s")
	r.Until("the server to stop", func() bool { return !overview().GetServer().GetRunning() })
	r.See("The model server is stopped")
}

// TestAnEngineThatCannotBeFetchedSaysWhy installs an engine with nothing beyond this computer to be reached.
func TestAnEngineThatCannotBeFetchedSaysWhy(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		// One engine to try, so its failure is the end of the job.
		if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "llamacpp.backend", Value: `"cpu"`}); err != nil {
			t.Fatal(err)
		}
	}})
	r.Go("On this computer")
	r.See("No engine is installed yet")
	r.Keys("i")
	r.See("failed")
	masked(r, "engine-failed-small")
	got, err := llamacppv1connect.NewLocalModelsServiceClient(r.Conn).Overview(background(t), &llamacppv1.OverviewRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got.GetEngine() != "" || len(got.GetJobs()) != 1 || got.GetJobs()[0].GetError() == "" {
		t.Fatalf("The server should hold one failed job and no engine: %v", got)
	}
	r.TabTo("listbox", "Models on this computer")
	r.Keys("enter")
	r.See("Clear")
	masked(r, "engine-failed-detail-small")
	can(r, "Clear", "d")
	r.See("No models here")
}
