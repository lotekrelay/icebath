package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
)

// engineName is the program the server starts for models on the computer. This test binary is that program when it runs under the name.
const engineName = "llama-server"

// init is the stand-in for the engine when the server started this binary as one. TestMain belongs to the shared harness.
func init() {
	if filepath.Base(os.Args[0]) == engineName {
		runEngine(os.Args[1:])
		os.Exit(0)
	}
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

func overview(r *rig) *llamacppv1.OverviewResponse {
	r.t.Helper()
	return ask(r, llamacppv1connect.NewLocalModelsServiceClient(r.Conn).Overview, &llamacppv1.OverviewRequest{})
}

// TestAModelIsDownloaded downloads a model from a stand-in for the hub: it shows how far it is, is paused, goes on, is cancelled, and is fetched whole.
func TestAModelIsDownloaded(t *testing.T) {
	for name, o := range map[string]options{"dark": {}, "phone": {Phone: true}} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t)
			o.Path, o.Prepare = "local-models", h.through
			r := open(t, o)
			r.See("No models here yet")
			r.Press("Escape", "n")
			r.Until("the catalog", `[...document.querySelectorAll('.grid .name')].some(e => e.innerText.includes('small') || e.innerText.includes('Small'))`)
			r.See("will not fit")
			r.take("local-catalog-" + name)
			row := func(text string) {
				t.Helper()
				r.Until("the row "+text, `[...document.querySelectorAll('.grid tr[data-row]')].some(e => e.innerText.toLowerCase().includes(`+quoted(text)+`))`)
				r.Eval(`[...document.querySelectorAll('.grid tr[data-row]')].find(e => e.innerText.toLowerCase().includes(`+quoted(text)+`)).focus()`, nil)
				r.Press("Enter")
				r.Until("the sheet of it", inDialog)
			}
			row("will not fit")
			r.Until("why it does not fit, and no way to download it", inDialog+`.innerText.includes('It will not fit in memory.') && ![...document.querySelectorAll('[role=dialog] button')].some(b => b.innerText.startsWith('Download'))`)
			r.take("local-too-large-" + name)
			r.Press("Escape")
			r.Until("no sheet", `!`+inDialog)
			row("recommended")
			r.Until("the button to download it", focused(`e.innerText.startsWith('Download it')`))
			r.take("local-fits-" + name)
			r.Press("Enter")
			r.Eventually("the download", func() bool {
				all := overview(r).GetJobs()
				return len(all) == 1 && all[0].GetState() == "running" && all[0].GetDone() > 0
			})
			r.Until("how far it is", `document.querySelector('.job .meter') && document.querySelector('.job .num').innerText.includes(' of ')`)
			r.take("local-downloading-" + name)
			r.Reach("Pause")
			r.Press("Enter")
			r.Eventually("the pause", func() bool { return overview(r).GetJobs()[0].GetState() == "paused" })
			r.Until("it on the page", `document.querySelector('.job').dataset.job === 'paused'`)
			r.take("local-paused-" + name)
			r.Reach("Go on")
			r.Press("Enter")
			r.Eventually("the download again", func() bool { return overview(r).GetJobs()[0].GetState() == "running" })
			r.Reach("Cancel")
			r.Press("Enter")
			r.Until("the job to go, after a question where the server deletes something", `!document.querySelector('.job') || `+inDialog)
			if r.Has("[role=dialog]") {
				r.ReachBack("Cancel it")
				r.Press("Enter")
			}
			r.Eventually("no download", func() bool { return len(overview(r).GetJobs()) == 0 && len(overview(r).GetModels()) == 0 })
			h.release()
			r.Press("n")
			row("recommended")
			r.Until("the button", focused(`e.innerText.startsWith('Download it')`))
			r.Press("Enter")
			r.Eventually("the model", func() bool { return len(overview(r).GetModels()) == 1 })
			r.Until("it on the page", `document.querySelector('.dh h2')?.innerText.includes('Small')`)
			r.take("local-downloaded-" + name)
			r.Reach("Only make it the default")
			r.Press("Enter")
			r.Eventually("the default", func() bool { return overview(r).GetPrimary() == overview(r).GetModels()[0].GetId() })
			r.Reach("Delete")
			r.Press("Enter")
			r.Until("the question", inDialog)
			r.ReachBack("Delete")
			r.Press("Enter")
			r.Eventually("no model", func() bool { return len(overview(r).GetModels()) == 0 })
		})
	}
}

// TestAModelRunsHere starts the model server, loads a model, unloads it and stops the server, with a stand-in for the engine.
func TestAModelRunsHere(t *testing.T) {
	r := open(t, options{Path: "local-models", Prepare: func(r *rig) { installEngine(t, r.Dir); r.Restart() }})
	inMemory := func() bool { all := overview(r).GetLoaded(); return len(all) == 1 && all[0].GetStatus() != "loading" }
	r.See("The model server is stopped")
	r.Press("Escape")
	r.Until("the model", `document.querySelector('.dh h2')?.innerText.includes('Small')`)
	r.Reach("Start the server")
	r.Press("Enter")
	r.Eventually("the server to run", func() bool { return overview(r).GetServer().GetRunning() })
	r.See("The model server runs, with 0 of")
	r.Reach("Start and use it")
	r.Press("Enter")
	r.Within(2*patience, "the model in memory", `document.querySelector('.srv .st.ok')?.innerText === 'in memory'`)
	r.Eventually("it in the server", inMemory)
	r.Eventually("the default", func() bool { return overview(r).GetPrimary() == overview(r).GetModels()[0].GetId() })
	r.take("local-loaded")
	r.Reach("Unload it")
	r.Press("Enter")
	r.Eventually("the model to leave memory", func() bool { return len(overview(r).GetLoaded()) == 0 })
	r.Reach("Load it")
	r.Press("Enter")
	r.Eventually("the model in memory again", inMemory)
	r.ReachBack("Stop the server")
	r.Press("Enter")
	r.Eventually("the server to stop", func() bool { return !overview(r).GetServer().GetRunning() })
	r.See("The model server is stopped")
}

// TestAnEngineThatCannotBeFetchedSaysWhy installs an engine with nothing beyond this computer to be reached.
func TestAnEngineThatCannotBeFetchedSaysWhy(t *testing.T) {
	r := open(t, options{Path: "local-models", Prepare: func(r *rig) { setValue(r, "llamacpp.backend", `"cpu"`) }})
	r.See("No engine is installed yet")
	r.Press("Escape", "i")
	r.Within(2*patience, "the reason", `document.querySelector('.job[data-job=failed] .e')?.innerText.length > 10`)
	r.take("engine-failed")
	if got := overview(r); got.GetEngine() != "" || len(got.GetJobs()) != 1 || got.GetJobs()[0].GetError() == "" {
		t.Fatalf("The server should hold one failed job and no engine: %v", got.GetJobs())
	}
}
