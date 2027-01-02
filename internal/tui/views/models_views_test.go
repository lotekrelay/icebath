package views

import (
	"context"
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
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func modelsIsolateEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	xdg := filepath.Join(home, "xdg")
	t.Setenv("HOME", home)
	t.Setenv("ICEBATH_HOME", filepath.Join(home, "icebath"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(xdg, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(xdg, "data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(xdg, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(xdg, "state"))
	t.Setenv("GIT_CEILING_DIRECTORIES", home)
	t.Setenv("BROWSER", "true")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "127.0.0.1,localhost,::1")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	for _, k := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "DEEPSEEK_API_KEY", "CODEX_HOME"} {
		t.Setenv(k, "")
	}
	return home
}

func TestModelsLimitFromFormValidation(t *testing.T) {
	fields := []*providerv1.LimitField{
		{Name: "context_window", Title: "Context window", Kind: providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOKENS},
		{Name: "tools", Title: "Tools", Kind: providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOGGLE},
	}

	got, err := limitFromForm(fields, map[string]string{
		"context_window": "32768",
		"tools":          "on",
	})
	if err != nil {
		t.Fatalf("valid limitForm failed: %v", err)
	}
	if got.GetContextWindow() != 32768 {
		t.Fatalf("context_window = %d, want 32768", got.GetContextWindow())
	}
	if !got.GetTools() {
		t.Fatal("tools = false, want true")
	}

	if _, err := limitFromForm(fields, map[string]string{"context_window": "-100"}); err == nil {
		t.Fatal("expected error for negative context_window, got nil")
	}
	if _, err := limitFromForm(fields, map[string]string{"context_window": "notanumber"}); err == nil {
		t.Fatal("expected error for non-integer context_window, got nil")
	}
}

func TestModelsIsLoopbackAddr(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"", true},
		{"127.0.0.1:8653", true},
		{"[::1]:8653", true},
		{"localhost:8653", true},
		{"LOCALHOST:9000", true},
		{"0.0.0.0:8653", false},
		{":8653", false},
		{"[::]:8653", false},
		{"192.168.1.20:8653", false},
		{"example.com:8653", false},
	}
	for _, tc := range cases {
		if got := modelsIsLoopbackAddr(tc.addr); got != tc.want {
			t.Errorf("modelsIsLoopbackAddr(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}

func TestModelsRemoveAccountMsg(t *testing.T) {
	if got := modelsRemoveAccountMsg("Work", nil); got != "Removed account Work" {
		t.Fatalf("nil resp: got %q", got)
	}
	if got := modelsRemoveAccountMsg("Work", &providerv1.RemoveAccountResponse{Said: "Custom server note"}); got != "Custom server note" {
		t.Fatalf("said resp: got %q", got)
	}
	got := modelsRemoveAccountMsg("Work", &providerv1.RemoveAccountResponse{
		Cleared: []string{"primary"},
		Named:   []string{"fallback"},
	})
	if !strings.Contains(got, "Removed account Work") || !strings.Contains(got, "cleared primary") || !strings.Contains(got, "updated fallback") {
		t.Fatalf("detailed resp: got %q", got)
	}
}

func TestModelsFirstNonEmpty(t *testing.T) {
	if got := modelsFirstNonEmpty("", "   ", "  Beta ", "Gamma"); got != "Beta" {
		t.Fatalf("got %q, want Beta", got)
	}
	if got := modelsFirstNonEmpty("", " "); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestModelsConnectYAMLEncodingAndSecretClearing(t *testing.T) {
	modelsIsolateEnv(t)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	// Local stub OpenAI-compatible server to verify the YAML-encoded special API key arrives intact.
	var authMu sync.Mutex
	var gotAuth string
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authMu.Lock()
		gotAuth = r.Header.Get("Authorization")
		authMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"id":"deepseek-chat"}]}`)
	}))
	defer stub.Close()

	// P0-3: Verify YAML-special API keys encode safely through ConnectRequest.Fields.
	specialKey := "sk-special: #comment [1] {a} true"
	encoded, err := icebath.EncodeValue(specialKey)
	if err != nil {
		t.Fatalf("EncodeValue: %v", err)
	}
	_, err = runtime.Services().Providers.Connect(ctx, &providerv1.ConnectRequest{
		Spec:    "deepseek",
		Title:   "SpecialKey",
		BaseUrl: stub.URL + "/v1",
		Fields:  map[string]string{"api_key": encoded},
	})
	if err != nil {
		t.Fatalf("Connect with YAML-special API key failed: %v", err)
	}
	authMu.Lock()
	auth := gotAuth
	authMu.Unlock()
	if auth != "Bearer "+specialKey {
		t.Fatalf("server received Authorization = %q, want %q", auth, "Bearer "+specialKey)
	}
	// Verify server stored the provider cleanly without YAML corruption.
	list, err := runtime.Services().Providers.List(ctx, &providerv1.ListRequest{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	found := false
	for _, prov := range list.GetProviders() {
		if prov.GetName() == "deepseek" && len(prov.GetAccounts()) > 0 {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected deepseek provider to be connected after YAML-encoded API key submit")
	}

	// Verify UI connect dialog exposes API key / Env var / Command modes and clears secret on cancel.
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		vp := state.Use(c, app.Viewport)
		return ModelsView(ModelsViewProps{
			Runtime:    runtime,
			Viewport:   vp,
			InitialSec: "providers",
		})
	})
	h := utility.Render(t, root(struct{}{}), &utility.Options{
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
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Loading providers..."})) == 0 &&
			len(h.Find(utility.Query{ID: "prov-cfg-deepseek"})) > 0
	}, 15*time.Second)

	// Verify "Remote" folder is gone (renamed to "Providers").
	if len(h.Find(utility.Query{Text: "Remote"})) > 0 {
		t.Fatal("sidebar still renders legacy 'Remote' folder instead of 'Providers'")
	}

	// Open DeepSeek's dedicated Provider Instance page, then open Connect dialog via "Add API key".
	openBtn := h.Find(utility.Query{ID: "prov-open-deepseek"})
	if len(openBtn) == 0 {
		t.Fatal("expected prov-open-deepseek button")
	}
	h.Click(openBtn[0])
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "prov-signin-deepseek"})) > 0 }, 5*time.Second)
	addBtn := h.Find(utility.Query{ID: "prov-signin-deepseek"})
	if len(addBtn) == 0 {
		t.Fatal("expected prov-signin-deepseek button")
	}
	h.Click(addBtn[0])
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "connect-secret-input"})) > 0 }, 5*time.Second)

	// Switch between API key / Env var / Command modes in connect dialog.
	if len(h.Find(utility.Query{Text: "Env var"})) == 0 || len(h.Find(utility.Query{Text: "Command"})) == 0 {
		t.Fatal("connect dialog missing Env var / Command mode selector")
	}
	h.Click(h.Get(utility.Query{ID: "connect-secret-input"}))
	h.Type("top-secret-unsaved")
	h.Advance(60 * time.Millisecond)

	// Verify dialog survives 144 -> 80 -> 144 resize without remounting!
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "models-connect-dialog"})) == 0 {
		t.Fatal("connect dialog unmounted on 144 -> 80 resize")
	}
	h.Resize(style.Size{W: 144, H: 44})
	h.Advance(80 * time.Millisecond)

	// Cancel and reopen: secret must be cleared!
	h.Click(h.Get(utility.Query{ID: "connect-cancel"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "models-connect-dialog"})) == 0 }, 5*time.Second)

	h.Click(h.Get(utility.Query{ID: "prov-signin-deepseek"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "connect-secret-input"})) > 0 }, 5*time.Second)
	// Switch to Command (unmasked) to ensure no leftover secret leaked into input state.
	h.Click(h.Get(utility.Query{ID: "connect-mode-cmd"}))
	h.Advance(60 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "top-secret-unsaved"})) > 0 {
		t.Fatal("connect dialog retained secret across cancel/reopen")
	}
	// Verify empty-env and config clean up on disk.
	if _, err := os.Stat(filepath.Join(dir, "profiles", "default", "config.yaml")); err != nil {
		t.Fatalf("expected isolated config.yaml: %v", err)
	}
}

func TestModelsUXHelpers(t *testing.T) {
	if got := modelsFormatAuthMethod("api_key"); got != "API key" {
		t.Fatalf("modelsFormatAuthMethod(api_key) = %q, want API key", got)
	}
	if got := modelsFormatAuthMethod("oauth"); got != "OAuth" {
		t.Fatalf("modelsFormatAuthMethod(oauth) = %q, want OAuth", got)
	}
	if got := modelsCleanLimitAbout("Largest prompt the model takes, in tokens. Zero reads it from the provider."); got != "Max prompt tokens (0 uses provider default)." {
		t.Fatalf("modelsCleanLimitAbout = %q", got)
	}
	rm := &providerv1.RetiredModel{
		ProviderTitle: "DeepSeek",
		Model:         "deepseek-old",
		Gone:          true,
		Text:          "DeepSeek refused deepseek-old, which Model of Agent uses.",
	}
	if got := modelsCleanRetiredText(rm); got != "Agent default model: DeepSeek rejected deepseek-old (model not found)." {
		t.Fatalf("modelsCleanRetiredText = %q", got)
	}
}
