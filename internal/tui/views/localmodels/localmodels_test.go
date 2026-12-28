package localmodels

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

func TestParse(t *testing.T) {
	for arg, want := range map[string]place{
		"":                              {tab: tabOverview},
		"status":                        {tab: tabOverview},
		"models":                        {tab: tabModels},
		"check model-a":                 {tab: tabModels, ref: "model-a"},
		"use vendor/model-a":            {tab: tabCatalog, repo: "vendor/model-a"},
		"use model-a":                   {tab: tabModels, ref: "model-a"},
		"catalog":                       {tab: tabCatalog},
		"search small model":            {tab: tabSearch, ref: "small model"},
		"files vendor/model-a":          {tab: tabSearch, repo: "vendor/model-a"},
		"download vendor/model-a x.bin": {tab: tabSearch, repo: "vendor/model-a"},
		"servers":                       {tab: tabOverview, servers: true},
		"jobs":                          {tab: tabJobs},
		"pause job-1":                   {tab: tabJobs, ref: "job-1"},
		"engine":                        {tab: tabEngines},
		"retry engine-a":                {tab: tabEngines, ref: "engine-a"},
		"model-a":                       {tab: tabModels, ref: "model-a"},
	} {
		if got := parse(arg); got != want {
			t.Errorf("parse(%q) = %+v, want %+v", arg, got, want)
		}
	}
	for typed, want := range map[string]string{
		"vendor/model-a": "vendor/model-a", " https://huggingface.co/vendor/model-a/tree/main ": "vendor/model-a", "hf.co/vendor/model-a/": "vendor/model-a",
	} {
		if got := repoName(typed); got != want {
			t.Errorf("repoName(%q) = %q, want %q", typed, got, want)
		}
	}
}

// TestDownload downloads a model from the hub, makes it the default, checks it and deletes it.
func TestDownload(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "llamacpp", "", wide)
	w.see("No engine is installed")
	w.print()

	w.tab("Search")
	w.see("Search by model name or author")
	w.Type("model-a")
	w.Press("enter")
	w.see(quickRepo)
	w.print()
	w.press("License")
	w.see("The license is license-a.")
	w.Press("esc")
	w.gone("The license is license-a.")

	w.press("Builds")
	w.see("License: license-a")
	w.see("Q8_0")
	w.print()
	w.press("Download this build")
	w.see("Downloaded")
	w.see("Ended")
	w.print()
	env.Back()
	env.Back()
	w.see("Terms") // The search results are still shown.

	w.tab("Models")
	w.see("On disk")
	w.print()
	w.press("Make default")
	w.see("Default ")
	w.press("Check files")
	w.see("Verified")
	w.print()
	env.Back()
	w.see("Make default")
	w.tab("Overview")
	w.see("1 model")
	w.print()

	w.tab("Catalog")
	w.see("Model B")
	w.see("Downloaded")
	w.print()
	w.press("Refresh from Hugging Face")
	w.see("Catalog refreshed")
	w.press("Reload")

	w.tab("Models")
	w.press("Delete")
	w.see("default model")
	w.press("Yes")
	w.see("There are no models on the server's computer")

	w.tab("Jobs")
	w.see("Check: ")
	w.see("Download: ")
	w.print()
}

// TestJob pauses a download, resumes it, and removes it while it is running.
func TestJob(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "llamacpp", "files "+stuckRepo, wide)
	w.see("Q4_K_M")
	w.press("Download the best build")
	w.see("Downloading")
	w.see("Pause")
	w.print()
	w.press("Pause")
	w.see("Partial download saved")
	w.see("Resume")
	w.print()
	w.press("Resume")
	w.see("Running")
	w.press("Remove")
	w.see("It is still running")
	w.press("Yes")
	w.see("Q4_K_M")
	w.press("All local models")
	w.see("Jobs")
	w.tab("Jobs")
	w.see("There are no jobs.")
	w.press("Reload")
	w.see("There are no jobs.")
	w.print()
}

// TestCatalogPage opens a catalog model and tries to use it. That fails because the test cannot download an engine.
func TestCatalogPage(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "llamacpp", "catalog", small)
	w.see("Model A")
	w.print()
	w.press("All builds")
	w.see("Q8_0")
	env.Back()
	w.see("Model A")
	env.Push("Model A", fitPage(quickRepo))
	w.see("On Hugging Face")
	w.print()
	w.press("Use it")
	w.see("make it the default for new")
	w.press("Yes")
	w.see("Use: " + quickRepo)
	w.see("Failed")
	w.print()
	w.press("Try again")
	w.see("Failed")
}

// TestServer starts the server without an engine, loads a missing model, and chooses an engine.
func TestServer(t *testing.T) {
	env := kittest.Start(t, Views()...)
	d := desk{env}
	w := open(t, env, "llamacpp", "status", small)
	w.see("Start the server")
	w.print()
	w.press("Start the server")
	w.see("Start: ")
	w.see("Failed")
	w.print()
	env.Back()
	w.see("Install the engine")
	w.press("Install the engine")
	w.see("Download and install the best engine")
	w.press("Yes")
	w.see("Install: ")
	w.see("Failed")
	env.Back()
	w.see("Other servers")

	overview, err := d.models().Overview(context.Background(), &llamacppv1.OverviewRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var engine *llamacppv1.Rung
	for _, e := range overview.GetLadder() {
		if e.GetFailed() != "" {
			engine = e
		}
	}
	if engine == nil {
		t.Fatalf("no engine failed in %v", overview.GetLadder())
	}
	env.Open("llamacpp", "retry "+engine.GetBackend())
	w.see("The server starts on the best engine that works.")
	w.print()
	w.press("Try again")
	w.see("Cleared the startup failure")
	w.see("Not installed")
	w.press("Choose this engine")
	w.see("The server starts on " + engine.GetTitle() + ", the engine chosen in the settings.")
	w.press("Choose automatically")
	w.see("The server starts on the best engine that works.")

	// If the profile does not have the provider, the load asks to add it and then continues.
	env.Go("Load", func(ctx context.Context) error { return d.load(ctx, "model-z") })
	w.see("This profile has no provider for local models")
	w.press("Add provider")
	w.see("Load: model-z")
	w.see("is not downloaded")
	w.print()
	if err := d.unload(context.Background(), "model-z"); err == nil {
		t.Error("unload did not return an error while the server was stopped")
	}
}

// TestServers finds another server on this computer and adds it as a provider.
func TestServers(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Server", "llama.cpp")
		switch r.URL.Path {
		case "/v1/models", "/models":
			w.Write([]byte(`{"object":"list","data":[{"id":"model-c","object":"model","owned_by":"llamacpp"}]}`))
		case "/health":
			w.Write([]byte(`{"status":"ok"}`))
		case "/props":
			w.Write([]byte(`{"build_info":"b1","default_generation_settings":{"n_ctx":4096},"total_slots":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer other.Close()
	at, _ := url.Parse(other.URL)
	env := kittest.Start(t, Views()...)
	if _, err := (desk{env}).config().Set(context.Background(), &configv1.SetRequest{Key: portsKey, Value: `["` + at.Port() + `"]`}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "llamacpp", "add "+at.Port(), wide)
	w.see("model-c")
	w.print()
	w.press("Add as a provider")
	w.see("Open the provider")
	w.print()
}

// TestRunning shows a server with loaded models and a running job. It uses made-up data because tests do not have an engine.
func TestRunning(t *testing.T) {
	env := kittest.Start(t, Views()...)
	record, _ := anypb.New(&providerv1.ModelJob{Model: "vendor/model-b"})
	r := &llamacppv1.OverviewResponse{
		Gpus:        []*llamacppv1.Gpu{{Name: "GPU A", Memory: 16 << 30, Free: 9 << 30, Busy: 12, Driver: "driver 1"}},
		MemoryTotal: 64 << 30, MemoryAvailable: 40 << 30, BudgetGpu: 14 << 30, BudgetRam: 50 << 30, Choice: anyEngine, Enabled: true,
		Ladder: []*llamacppv1.Rung{{Backend: "engine-a", Title: "Engine A", Installed: "b10"}}, Engine: "engine-a", EngineVersion: "b10",
		Server: &llamacppv1.Server{Running: true, Pid: 12, Port: 18434, Backend: "engine-a", Version: "b10", SinceUnix: time.Now().Unix() - 60,
			Most: 4, Log: "/logs/llama-server.log", Restarts: 1},
		Loaded: []*llamacppv1.Loaded{{Id: "model-a", Status: "loaded", Window: 32768, Memory: 8 << 30, Layers: 30, Of: 32, Spilled: true},
			{Id: "model-b", Status: "loading", Percent: 40}},
		Models: []*llamacppv1.Model{{Id: "model-a", Size: 7 << 30, Reach: 65536, Tools: true, Quant: "Q4"},
			{Id: "model-c", Problem: "Invalid model file."}},
		Primary: "model-a", Unready: "The supervision waits.",
		Jobs: []*runnerv1.Job{{Id: "1", Kind: "download", Title: "vendor/model-b", State: "running", Phase: "Downloading", Done: 1 << 30, Total: 4 << 30,
			Unit: "bytes", Rate: 30 << 20, Left: durationpb.New(100 * time.Second), Started: timestamppb.Now(), Record: record}},
	}
	show := func(string) {}
	h := kittest.Mount(t, env, overviewTab(overviewProps{overview: r, show: show}), wide)
	for _, want := range []string{"Running on port 18434", "The supervision waits.", "Loading, 40%", "Download: vendor/model-b", "Unload", "Stop the server"} {
		h.ExpectText(want)
	}
	t.Log("\n" + h.Screen().String())
	h.Press("s")
	h.ExpectText("Its models are unloaded")

	h = kittest.Mount(t, env, modelsTab(modelsProps{overview: r, show: show, pick: newPick("model-c")}), wide)
	h.ExpectText("Default, in memory")
	h.ExpectText("Broken")
	t.Log("\n" + h.Screen().String())
}
