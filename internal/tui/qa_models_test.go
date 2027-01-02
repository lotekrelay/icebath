package tui_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// fakeLMStudio answers the LM Studio endpoints, a token refresh and an OpenRouter usage query.
func fakeLMStudio() *httptest.Server {
	var mu sync.Mutex
	loaded := map[string]bool{}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/models", "/v1/models":
			var list []map[string]any
			for _, id := range []string{"qwen3-8b", "gemma-3-4b", "mistral-7b"} {
				inst := []map[string]any{}
				if loaded[id] {
					inst = append(inst, map[string]any{"id": id, "config": map[string]any{"context_length": 8192}})
				}
				list = append(list, map[string]any{"id": id, "key": id, "type": "llm", "max_context_length": 32768, "loaded_instances": inst})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"models": list, "data": list})
		case "/api/v1/models/load":
			id, _ := body["model"].(string)
			loaded[id] = true
			_ = json.NewEncoder(w).Encode(map[string]any{"instance_id": id, "load_config": map[string]any{"context_length": 8192}})
		case "/api/v1/models/unload":
			id, _ := body["instance_id"].(string)
			delete(loaded, id)
			_ = json.NewEncoder(w).Encode(map[string]any{"instance_id": id})
		case "/oauth/token":
			fmt.Fprint(w, `{"status":"success","access_token":"qa-renewed","expired_in":7200}`)
		case "/router/credits":
			fmt.Fprint(w, `{"data":{"total_credits":20,"total_usage":5}}`)
		case "/router/key":
			fmt.Fprint(w, `{"data":{"limit":10,"limit_remaining":4,"usage":6}}`)
		default:
			http.NotFound(w, r)
		}
	}))
}

// fakeLlamaServer answers what icebath probes to detect a llama.cpp server.
func fakeLlamaServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/props":
			fmt.Fprint(w, `{"default_generation_settings":{"n_ctx":4096}}`)
		case "/models", "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"phi-4-mini","status":{"value":"loaded"}},{"id":"qwen3-4b","status":{"value":"unloaded"}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
}

const fakeCodex = `#!/usr/bin/env python3
import json, sys
if "--version" in sys.argv:
    print("codex-cli 0.150.0")
    sys.exit(0)
answers = {
    "initialize": {"userAgent": "codex"},
    "account/read": {"account": {"type": "chatgpt", "email": "qa@example.com", "planType": "plus"}, "requiresOpenaiAuth": True},
    "account/rateLimits/read": {"rateLimits": {"primary": {"usedPercent": 35, "windowDurationMins": 300}}},
    "account/logout": {},
    "plugin/list": {"marketplaces": [{"name": "official", "plugins": [{"name": "figma", "installed": True, "enabled": True, "availability": "AVAILABLE"}]}]},
    "mcpServerStatus/list": {"data": [{"name": "docs", "tools": {"search": {}}, "authStatus": "unsupported"}]},
}
for line in sys.stdin:
    msg = json.loads(line)
    if "id" in msg and "method" in msg:
        print(json.dumps({"jsonrpc": "2.0", "id": msg["id"], "result": answers.get(msg["method"], {})}), flush=True)
`

// tinyGGUF returns the header of a small valid GGUF model.
func tinyGGUF() []byte {
	var body, infos, out bytes.Buffer
	le := binary.LittleEndian
	text := func(w *bytes.Buffer, s string) {
		_ = binary.Write(w, le, uint64(len(s)))
		w.WriteString(s)
	}
	pairs := 0
	str := func(k, v string) {
		text(&body, k)
		_ = binary.Write(&body, le, uint32(8))
		text(&body, v)
		pairs++
	}
	u32 := func(k string, v uint32) {
		text(&body, k)
		_ = binary.Write(&body, le, uint32(4))
		_ = binary.Write(&body, le, v)
		pairs++
	}
	str("general.architecture", "llama")
	str("general.name", "Tiny Llama")
	u32("general.file_type", 15)
	u32("llama.block_count", 2)
	u32("llama.context_length", 4096)
	u32("llama.embedding_length", 64)
	u32("llama.attention.head_count", 4)
	u32("llama.attention.head_count_kv", 2)
	text(&infos, "token_embd.weight")
	_ = binary.Write(&infos, le, uint32(2))
	_ = binary.Write(&infos, le, uint64(64))
	_ = binary.Write(&infos, le, uint64(10))
	_ = binary.Write(&infos, le, uint32(0))
	_ = binary.Write(&infos, le, uint64(0))
	out.WriteString("GGUF")
	_ = binary.Write(&out, le, uint32(3))
	_ = binary.Write(&out, le, uint64(1))
	_ = binary.Write(&out, le, uint64(pairs))
	out.Write(body.Bytes())
	out.Write(infos.Bytes())
	out.Write(make([]byte, 4096))
	return out.Bytes()
}

func qaDirFor(t *testing.T) string {
	if dir := os.Getenv("ICEBATH_QA_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(t.TempDir(), "qa")
}

func renderModels(t *testing.T, runtime *rt.Runtime) *utility.Harness {
	t.Helper()
	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile: app.ProfileTrueColor,
				MouseSGR:     true,
				UnicodeCore:  true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)
	clickID(t, h, "hdr-search")
	h.Type("Models")
	h.Press("enter")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Loading providers..."})) == 0 }, 8*time.Second)
	return h
}

func TestQAModels(t *testing.T) {
	qaDir := qaDirFor(t)
	dir := t.TempDir()
	home := t.TempDir()
	// Keep real credentials and the outside network out of the test.
	t.Setenv("HOME", home)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("QA_MODELS_KEY", "sk-qa-from-env")
	for _, name := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "CODEX_HOME"} {
		t.Setenv(name, "")
	}
	t.Setenv("DEEPSEEK_API_KEY", "sk-qa-detected")

	lm, llama := fakeLMStudio(), fakeLlamaServer()
	defer lm.Close()
	defer llama.Close()
	llamaPort := llama.URL[strings.LastIndex(llama.URL, ":")+1:]

	codex := filepath.Join(home, "codex")
	write := func(path string, data []byte, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, mode); err != nil {
			t.Fatal(err)
		}
	}
	write(codex, []byte(fakeCodex), 0o755)
	write(filepath.Join(dir, "config.yaml"), []byte("llamacpp:\n  detect_ports: [\""+llamaPort+"\"]\n"), 0o600)
	write(filepath.Join(dir, "profiles", "default", "config.yaml"), []byte(fmt.Sprintf(`
agent:
  provider: deepseek
  model: deepseek-old
codex_app:
  program: %s
  folder: %s
providers:
  deepseek:
    type: deepseek
    discover: false
    models: [deepseek-chat, deepseek-reasoner]
    accounts:
      main: {title: Main, api_key: sk-qa-deepseek}
  studio:
    type: lmstudio
    title: Studio
    base_url: %s/v1
    accounts:
      work: {title: Work, api_key: sk-qa-work, priority: 0}
      home: {title: Home, key_env: QA_MODELS_KEY, priority: 1}
      command: {title: Command, key_cmd: "echo sk-qa-command", priority: 2}
  minimax:
    type: minimax-oauth
    accounts:
      plan: {title: Plan, access_token: qa-access, refresh_token: qa-refresh, expiry: %d, portal_base_url: "%s"}
  router:
    type: openrouter
    title: Router
    discover: false
    models: [qa/model]
    base_url: %s/router
    accounts:
      main: {title: Main, api_key: sk-qa-router}
  openai:
    type: openai
    accounts:
      team: {title: Team}
`, codex, filepath.Join(home, "codexhome"), lm.URL, time.Now().Add(time.Hour).UnixMilli(), lm.URL, lm.URL)), 0o600)
	fp := sha256.Sum256([]byte("https://api.deepseek.com/v1\x00"))
	learned, _ := json.Marshal(map[string]any{
		"deepseek\x00deepseek\x00" + hex.EncodeToString(fp[:8]): map[string]any{
			"deepseek-old": map[string]any{"gone": map[string]any{"said": "Model does not exist.", "at": time.Now()}},
		},
	})
	write(filepath.Join(dir, "profiles", "default", "cache", "learned_models.json"), learned, 0o600)
	write(filepath.Join(dir, "localmodels", "backends.json"), []byte(`{"cpu":{"reason":"missing libgomp.so.1","at":"2026-12-30T10:00:00Z","version":""}}`), 0o644)
	write(filepath.Join(dir, "models", "tiny-llama-Q4_K_M.gguf"), tinyGGUF(), 0o644)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	providers := runtime.Services().Providers
	provider := func(name string) *providerv1.Provider {
		resp, err := providers.List(ctx, &providerv1.ListRequest{})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		for _, p := range resp.GetProviders() {
			if p.GetName() == name {
				return p
			}
		}
		return nil
	}

	h := renderModels(t, runtime)
	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	sees := func(text string) bool { return len(h.Find(utility.Query{Text: text})) > 0 }
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				savePNG(t, h, qaDir, "models_failed.png")
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(20 * time.Millisecond)
			h.Advance(20 * time.Millisecond)
		}
		// Let the finished call reach the view before the next click.
		time.Sleep(150 * time.Millisecond)
		h.Advance(50 * time.Millisecond)
	}
	click := func(id string) {
		t.Helper()
		wait(id, func() bool { return has(id) })
		h.Act(func() { h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center) })
		h.Advance(300 * time.Millisecond)
		clickID(t, h, id)
	}
	pick := func(id, option string) {
		t.Helper()
		click(id)
		wait(option, func() bool { return len(h.Find(utility.Query{Role: "option", Text: option})) > 0 })
		opts := h.Find(utility.Query{Role: "option", Text: option})
		h.Click(opts[len(opts)-1])
		h.Advance(80 * time.Millisecond)
	}
	refill := func(id, text string) {
		t.Helper()
		click(id)
		h.Press("end")
		h.Press("ctrl+u")
		h.Type(text)
	}
	compact := func(name string) {
		h.Resize(style.Size{W: 80, H: 24})
		h.Advance(80 * time.Millisecond)
		savePNG(t, h, qaDir, name)
		h.Resize(style.Size{W: 144, H: 44})
		h.Advance(80 * time.Millisecond)
	}

	// Provider overview (Configured) + Routing (retired model & replacement) + Templates (Add provider)
	wait("configured providers", func() bool { return has("prov-cfg-studio") && has("prov-open-studio") })
	savePNG(t, h, qaDir, "models_01_providers.png")
	compact("models_01_providers_80x24.png")
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(80 * time.Millisecond)
	h.Act(func() { h.Get(utility.Query{ID: "prov-cfg-studio"}).ScrollIntoView(style.Start) })
	h.Advance(300 * time.Millisecond)
	savePNG(t, h, qaDir, "models_01b_card_80x24.png")
	h.Resize(style.Size{W: 144, H: 44})
	h.Advance(80 * time.Millisecond)

	// Verify Add provider (provider templates catalog excludes ACP coding agents)
	click("models-add-prov")
	wait("provider templates", func() bool { return has("models-spec-filter") && !has("spec-signin-acp") })
	savePNG(t, h, qaDir, "models_01c_templates.png")

	// Verify ACP coding agents live cleanly under Coding agents -> ACP agents
	h.Click(h.Find(utility.Query{Text: "ACP agents"})[0])
	wait("acp agents", func() bool { return sees("Coding agents (ACP)") })
	savePNG(t, h, qaDir, "models_01d_acp.png")

	// Verify Model routing page holds primary model, fallbacks, and retired models
	h.Click(h.Find(utility.Query{Text: "Routing"})[0])
	wait("retired model", func() bool { return has("retired-0") && has("models-primary-select") })
	savePNG(t, h, qaDir, "models_01e_routing.png")
	click("retired-0")
	wait("replacement", func() bool { return !has("retired-0") })

	// Back to Configured providers -> Studio settings
	h.Click(h.Find(utility.Query{Text: "Configured"})[0])
	wait("configured back", func() bool { return has("prov-cfg-studio") })

	// Provider settings: general (including zero-remount resize persistence & @round_robin order)
	h.Advance(6 * time.Second)
	click("prov-cfg-studio")
	wait("provider dialog", func() bool { return has("provcfg-name") })
	savePNG(t, h, qaDir, "models_02_general.png")
	compact("models_02_general_80x24.png")
	// Verify dialog + draft input survive crossing 104-col breakpoint without remount.
	refill("provcfg-name", "DraftPersist")
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(80 * time.Millisecond)
	if !has("provcfg-name") || !sees("DraftPersist") {
		t.Fatal("ProviderDialog or draft input was wiped when resizing across 104 cols")
	}
	h.Resize(style.Size{W: 144, H: 44})
	h.Advance(80 * time.Millisecond)
	click("provcfg-offered")
	wait("hidden", func() bool { return provider("studio").GetHidden() })
	click("provcfg-order-round-robin")
	wait("round robin order", func() bool {
		resp, err := runtime.Services().Config.Get(ctx, &configv1.GetRequest{Key: "providers.studio.account"})
		return err == nil && icebath.ValueText(resp.GetSetting().GetValue()) == "@round_robin"
	})
	click("provcfg-order-sequential")
	wait("sequential order", func() bool {
		resp, err := runtime.Services().Config.Get(ctx, &configv1.GetRequest{Key: "providers.studio.account"})
		v := icebath.ValueText(resp.GetSetting().GetValue())
		return err == nil && (v == "" || v == "@sequential")
	})
	click("provcfg-exhausted-rotate")
	wait("exhausted policy", func() bool { return provider("studio").GetOnExhausted() == "rotate" })
	click("provcfg-reset")
	wait("reset notice", func() bool { return sees("No limits to clear") })
	refill("provcfg-name", "Lab")
	click("provcfg-name-save")
	wait("rename", func() bool { return provider("lab") != nil && sees("Renamed to Lab") })

	// Models: default, offered list, load and unload
	click("provcfg-tab-models")
	wait("models", func() bool { return has("provcfg-model-gemma-3-4b") })
	pick("provcfg-default", "gemma-3-4b")
	wait("default model", func() bool { return provider("lab").GetDefaultModel() == "gemma-3-4b" })
	click("provcfg-model-mistral-7b")
	wait("offered models", func() bool { return len(provider("lab").GetModels()) == 3 })
	click("provcfg-load-qwen3-8b")
	wait("load job", func() bool { return sees("qwen3-8b is loaded in LM Studio") })
	h.Advance(200 * time.Millisecond)
	savePNG(t, h, qaDir, "models_04_models.png")
	compact("models_04_models_80x24.png")
	click("provcfg-unload-qwen3-8b")
	wait("unload", func() bool { return sees("Unloaded qwen3-8b") })
	click("provcfg-models-all")
	wait("offer all", func() bool { return len(provider("lab").GetModels()) <= 1 })

	// Overrides
	click("provcfg-tab-limits")
	click("provcfg-limit-add")
	wait("override form", func() bool { return has("provcfg-ov-context_window") })
	pick("provcfg-ov-model", "qwen3-8b")
	refill("provcfg-ov-context_window", "16000")
	pick("provcfg-ov-tools", "Off")
	savePNG(t, h, qaDir, "models_05_override_form.png")
	compact("models_05_override_form_80x24.png")
	click("provcfg-ov-save")
	wait("override row", func() bool { return has("provcfg-limit-rm-0") && sees("Context size: 16000") })
	savePNG(t, h, qaDir, "models_06_overrides.png")
	click("provcfg-limit-rm-0")
	click("provcfg-limit-rm-confirm-confirm")
	wait("override removed", func() bool { return sees("No overrides") })

	// Timeouts (including negative-number validation)
	click("provcfg-tab-timeouts")
	click("provcfg-timeout-add")
	pick("provcfg-ov-model", "qwen3-8b")
	refill("provcfg-ov-request", "-5")
	click("provcfg-ov-save")
	wait("negative timeout rejected", func() bool { return sees("Timeouts must be 0 or a positive") })
	refill("provcfg-ov-request", "120")
	refill("provcfg-ov-idle", "30")
	click("provcfg-ov-save")
	wait("timeout row", func() bool { return sees("Request 120s") })
	savePNG(t, h, qaDir, "models_07_timeouts.png")
	click("provcfg-timeout-rm-0")
	click("provcfg-timeout-rm-confirm-confirm")
	wait("timeout removed", func() bool { return sees("No model timeouts") })

	// Status
	click("provcfg-tab-status")
	wait("status", func() bool { return sees("Signs in with") })
	click("provcfg-check")
	h.Advance(200 * time.Millisecond)
	savePNG(t, h, qaDir, "models_08_status.png")
	click("models-provider-dialog-close")

	// Account settings (now cleanly inside each provider's dedicated Provider Instance page)
	click("prov-open-lab")
	wait("lab instance page", func() bool { return has("acc-cfg-lab-command") })
	savePNG(t, h, qaDir, "models_08c_provider_instance.png")
	order := func() string {
		var names []string
		for _, a := range provider("lab").GetAccounts() {
			names = append(names, a.GetName())
		}
		return strings.Join(names, ",")
	}
	click("acc-cfg-lab-command")
	wait("account dialog", func() bool { return has("acccfg-renew") })
	click("acccfg-rotate")
	wait("rotation", func() bool {
		for _, a := range provider("lab").GetAccounts() {
			if a.GetName() == "command" {
				return a.GetRotate()
			}
		}
		return false
	})
	savePNG(t, h, qaDir, "models_09_account.png")
	compact("models_09_account_80x24.png")
	before := order()
	click("acccfg-up")
	wait("account moved", func() bool { return order() != before })
	click("acccfg-renew")
	wait("renewed", func() bool { return sees("Renewed Command") })
	refill("acccfg-name", "Script")
	click("acccfg-name-save")
	wait("account renamed", func() bool { return strings.Contains(order(), "script") && sees("Script · Lab") })
	click("models-account-dialog-close")

	click("acc-cfg-lab-home")
	click("acccfg-keep")
	wait("key saved", func() bool { return sees("Saved key for Home") })
	click("models-account-dialog-close")

	// An account that signs in is signed out through the sign-in service
	h.Click(h.Find(utility.Query{Text: "Configured"})[0])
	click("prov-open-openai")
	wait("openai instance page", func() bool { return has("acc-cfg-openai-team") })
	click("acc-cfg-openai-team")
	wait("sign-in account", func() bool { return has("acccfg-signout") })
	savePNG(t, h, qaDir, "models_10_account_signin.png")
	click("acccfg-signout")
	click("acccfg-signout-confirm-confirm")
	wait("account removed", func() bool { return len(provider("openai").GetAccounts()) == 0 })

	// Token refresh through the sign-in service
	h.Click(h.Find(utility.Query{Text: "Configured"})[0])
	click("prov-open-minimax")
	wait("minimax instance page", func() bool { return has("acc-cfg-minimax-plan") })
	click("acc-cfg-minimax-plan")
	click("acccfg-renew")
	wait("token refresh", func() bool { return sees("Renewed the sign-in to MiniMax") })
	savePNG(t, h, qaDir, "models_10b_account_renewed.png")
	click("models-account-dialog-close")

	// Account usage and a detected credential
	h.Click(h.Find(utility.Query{Text: "Configured"})[0])
	wait("configured providers list", func() bool { return has("prov-cfg-router") })
	click("prov-cfg-router")
	click("provcfg-tab-status")
	wait("usage", func() bool { return sees("Credit left: $15.00") })
	savePNG(t, h, qaDir, "models_08b_usage.png")
	click("models-provider-dialog-close")
	click("prov-cfg-deepseek")
	click("provcfg-outside-0")
	wait("credential ignored", func() bool { return len(provider("deepseek").GetIgnored()) == 1 })
	savePNG(t, h, qaDir, "models_02b_detected.png")
	click("models-provider-dialog-close")

	// Provider sign-out
	click("prov-cfg-lab")
	refill("provcfg-address", "http://localhost"+strings.TrimPrefix(lm.URL, "http://127.0.0.1")+"/v1")
	click("provcfg-address-save")
	wait("key prompt", func() bool { return has("provcfg-address-key") })
	savePNG(t, h, qaDir, "models_03_address_key.png")
	refill("provcfg-address-key", "sk-qa-new")
	click("provcfg-address-key-save")
	click("provcfg-address-confirm-confirm")
	wait("new address", func() bool {
		return strings.Contains(provider("lab").GetBaseUrl(), "localhost") && !has("provcfg-address-key")
	})
	click("provcfg-signout")
	wait("sign-out confirm", func() bool { return has("provcfg-signout-confirm") })
	savePNG(t, h, qaDir, "models_11_signout_confirm.png")
	click("provcfg-signout-confirm-confirm")
	wait("signed out", func() bool { return len(provider("lab").GetAccounts()) == 0 })
	click("models-provider-dialog-close")

	// Sign-in proxy settings modal & terms consent gate
	if has("models-proxy-btn") {
		click("models-proxy-btn")
		wait("proxy dialog", func() bool { return has("proxy-dlg-enabled") && has("proxy-dlg-address") })
		click("proxy-dlg-enabled")
		wait("proxy consent", func() bool { return has("signin-proxy-consent") })
		click("signin-proxy-consent-cancel")
		wait("proxy consent closed", func() bool { return !has("signin-proxy-consent") })
		click("proxy-dlg-close")
		wait("proxy dialog closed", func() bool { return !has("models-proxy-dialog") })
	}

	// Codex app
	h.Click(h.Find(utility.Query{Text: "Codex app"})[0])
	wait("codex status", func() bool { return sees("figma") && has("codex-signout") })
	savePNG(t, h, qaDir, "models_12_codex.png")
	h.Resize(style.Size{W: 80, H: 24})
	wait("compact codex status", func() bool { return sees("figma") })
	savePNG(t, h, qaDir, "models_12_codex_80x24.png")
	h.Resize(style.Size{W: 144, H: 44})
	wait("codex status", func() bool { return sees("figma") })
	click("codex-use-openai")
	wait("codex on", func() bool {
		return provider("openai").GetApiMode() == "codex_app_server" && !sees("OpenAI  icebath agent")
	})
	h.Advance(6 * time.Second)
	savePNG(t, h, qaDir, "models_13_codex_use.png")
	click("codex-signout")
	click("codex-signout-confirm-confirm")
	h.Advance(300 * time.Millisecond)

	// Local runtime
	h.Advance(6 * time.Second)
	h.Click(h.Find(utility.Query{Text: "Runtime"})[0])
	wait("runtime", func() bool { return has("local-srv-add-"+llamaPort) && has("local-use-tiny-llama-Q4_K_M") })
	savePNG(t, h, qaDir, "models_14_runtime.png")
	compact("models_14_runtime_80x24.png")
	click("local-retry-cpu")
	wait("engine retry", func() bool { return !has("local-retry-cpu") })
	h.Advance(6 * time.Second)
	click("local-srv-add-" + llamaPort)
	wait("server added", func() bool { return !has("local-srv-add-" + llamaPort) })
	h.Advance(6 * time.Second)
	pick("local-use-tiny-llama-Q4_K_M-more", "Verify files")
	wait("verify job", func() bool { return sees("no recorded SHA-256 digest") })
	h.Advance(6 * time.Second)
	pick("local-use-tiny-llama-Q4_K_M-more", "Set as default")
	wait("local default", func() bool { return has("local-more-tiny-llama-Q4_K_M") })
	savePNG(t, h, qaDir, "models_15_runtime_after.png")
}

// TestQAModelsHub searches the public Hugging Face catalog. It only runs with ICEBATH_QA_NETWORK=1, and skips when the site cannot be reached.
func TestQAModelsHub(t *testing.T) {
	if os.Getenv("ICEBATH_QA_NETWORK") == "" {
		t.Skip("set ICEBATH_QA_NETWORK=1 to search the public Hugging Face catalog")
	}
	probe := http.Client{Timeout: 5 * time.Second}
	if resp, err := probe.Get("https://huggingface.co/api/models?limit=1"); err != nil {
		t.Skipf("Hugging Face is not reachable: %v", err)
	} else {
		resp.Body.Close()
	}
	qaDir := qaDirFor(t)
	t.Setenv("HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	h := renderModels(t, runtime)
	h.Click(h.Find(utility.Query{Text: "Catalog"})[0])
	clickID(t, h, "local-catalog-filter")
	h.Type("Qwen3-0.6B-GGUF")
	clickID(t, h, "local-hub-search")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Builds"})) > 0 }, 40*time.Second)
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "models_20_hub_results.png")
	h.Click(h.Find(utility.Query{Text: "Builds"})[0])
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "local-hub-dl-0"})) > 0 && len(h.Find(utility.Query{Text: "License:"})) > 0
	}, 60*time.Second)
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "models_21_hub_builds.png")
	h.Press("esc")

	// Resizing across 104 cols preserves Hugging Face search results and open dialogs without remounting.
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Builds"})) == 0 {
		t.Fatal("resizing across 104 cols wiped Hugging Face search results")
	}
	savePNG(t, h, qaDir, "models_20_hub_results_80x24.png")
	h.Click(h.Find(utility.Query{Text: "Builds"})[0])
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "local-hub-dl-0"})) > 0 }, 60*time.Second)
	h.Resize(style.Size{W: 144, H: 44})
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "local-hub-dl-0"})) == 0 {
		t.Fatal("resizing across 104 cols closed the Hugging Face builds dialog")
	}
	h.Press("esc")
}
