package tui_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// TestQAConfig drives the configuration pages of Settings against a live isolated server.
func TestQAConfig(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	cfg := runtime.Services().Config

	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile:  app.ProfileTrueColor,
				KittyGraphics: false,
				RoundedCaps:   false,
				MouseSGR:      true,
				UnicodeCore:   true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)

	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	hasText := func(s string) bool { return len(h.Find(utility.Query{Text: s})) > 0 }
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		h.WaitFor(cond, 12*time.Second)
		if !cond() {
			savePNG(t, h, qaDir, "config_fail.png")
			t.Fatalf("timed out waiting for %s", what)
		}
		h.Advance(100 * time.Millisecond)
	}
	show := func(id string) {
		t.Helper()
		el := h.Get(utility.Query{ID: id})
		h.Act(func() { el.ScrollIntoView(style.Center) })
		h.Advance(60 * time.Millisecond)
	}
	click := func(id string) {
		t.Helper()
		waitFor(id, func() bool { return has(id) })
		show(id)
		clickID(t, h, id)
	}
	typeIn := func(id, s string) {
		t.Helper()
		click(id)
		h.Press("end")
		for range 24 {
			h.Press("backspace")
		}
		h.Type(s)
		h.Advance(60 * time.Millisecond)
	}
	openPage := func(query, control string) {
		t.Helper()
		typeIn("settings-search", query)
		h.Advance(250 * time.Millisecond)
		waitFor("search hit for "+query, func() bool { return has("cfg-hit-0") && !hasText("Searching...") })
		click("cfg-hit-0")
		waitFor(control, func() bool { return has(control) })
	}
	stored := func(key string) string {
		t.Helper()
		resp, err := cfg.Get(ctx, &configv1.GetRequest{Key: key})
		if err != nil {
			t.Fatalf("Get %s: %v", key, err)
		}
		return resp.GetSetting().GetValue()
	}

	click("hdr-search")
	h.Type("Settings")
	h.Press("enter")
	waitFor("General settings", func() bool { return has("lang-open") })

	// Languages: pick for this window, browse, export, and go back to the profile's language.
	click("lang-open")
	waitFor("language list", func() bool { return has("lang-use-de") })
	savePNG(t, h, qaDir, "config_01_languages.png")
	click("lang-use-de")
	waitFor("German", func() bool { return runtime.Client().Language() == "de" && !has("lang-use-de") })
	click("lang-export-de")
	waitFor("export result", func() bool { return hasText("untranslated.yaml") })
	savePNG(t, h, qaDir, "config_02_language_export.png")
	click("lang-view-de")
	waitFor("catalog", func() bool { return has("lang-filter") })
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "config_03_language_catalog.png")
	click("lang-catalog-back")
	waitFor("language list again", func() bool { return has("lang-follow") })
	click("lang-follow")
	waitFor("English", func() bool { return runtime.Client().Language() == "en" && has("lang-use-de") })
	click("lang-close")

	// Watch: a change made elsewhere shows up, and language.use switches this window.
	if _, err := cfg.Set(ctx, &configv1.SetRequest{Key: "language.use", Value: "fr"}); err != nil {
		t.Fatalf("Set language.use: %v", err)
	}
	waitFor("window follows language.use", func() bool { return runtime.Client().Language() == "fr" })
	if _, err := cfg.Set(ctx, &configv1.SetRequest{Key: "language.use", Value: "null"}); err != nil {
		t.Fatalf("reset language.use: %v", err)
	}
	waitFor("window back to English", func() bool { return runtime.Client().Language() == "en" })

	// Tables: add, reject a taken name, edit, rename, remove.
	openPage("peers.list", "set-table-peers.list")
	click("set-table-peers.list")
	waitFor("peer list", func() bool { return has("set-table-add") })
	savePNG(t, h, qaDir, "config_04_table_empty.png")
	addPeer := func(name string) {
		click("set-table-add")
		waitFor("peer form", func() bool { return has("set-field-url") })
		typeIn("set-table-name", name)
		typeIn("set-field-url", "https://"+name+".example.com")
		click("set-table-form-save")
	}
	addPeer("alpha")
	waitFor("alpha", func() bool { return has("set-table-edit-alpha") })
	addPeer("alpha")
	waitFor("taken name", func() bool { return hasText("already holds") })
	savePNG(t, h, qaDir, "config_05_table_form_error.png")
	click("set-table-form-cancel")
	click("set-table-edit-alpha")
	waitFor("edit form", func() bool { return has("set-field-note") })
	typeIn("set-table-name", "beta")
	typeIn("set-field-note", "build box")
	click("set-table-form-save")
	waitFor("beta", func() bool { return has("set-table-edit-beta") && !has("set-table-edit-alpha") })
	if v := stored("peers.list"); !strings.Contains(v, "beta") || !strings.Contains(v, "build box") || !strings.Contains(v, "https://alpha.example.com") {
		t.Fatalf("peers.list after rename = %s", v)
	}
	savePNG(t, h, qaDir, "config_06_table_entries.png")
	click("set-table-rm-beta")
	waitFor("remove confirm", func() bool { return has("set-table-remove-confirm") })
	click("set-table-remove-confirm")
	waitFor("no peers", func() bool { return has("set-table-add") && !has("set-table-edit-beta") })
	if v := stored("peers.list"); strings.Contains(v, "beta") {
		t.Fatalf("peers.list after remove = %s", v)
	}
	click("set-table-done")

	// Validate: a bad value is flagged while typing. Watch: an outside change replaces the shown value.
	attempts := "context.compression.max_attempts"
	openPage(attempts, "set-input-"+attempts)
	typeIn("set-input-"+attempts, "many")
	h.Advance(400 * time.Millisecond)
	waitFor("inline problem", func() bool { return hasText("Enter a number") })
	savePNG(t, h, qaDir, "config_07_validate.png")
	tail := "context.compression.min_tail_user_messages"
	if _, err := cfg.Set(ctx, &configv1.SetRequest{Key: tail, Value: "7"}); err != nil {
		t.Fatalf("Set %s: %v", tail, err)
	}
	waitFor("outside change", func() bool { return has("set-reset-" + tail) })

	// Lists show what they hold and save edits.
	openPage("voice.stop_phrases", "set-input-voice.stop_phrases")
	if !hasText("[stop]") {
		t.Fatalf("the stop phrases row does not show its value")
	}
	typeIn("set-input-voice.stop_phrases", "[stop, all done]")
	h.Press("enter")
	waitFor("saved list", func() bool { return strings.Contains(stored("voice.stop_phrases"), "all done") })

	// List settings with a picker add, reorder, remove, and save a YAML list.
	modelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"alpha-1","object":"model"},{"id":"beta-2","object":"model"}]}`))
	}))
	defer modelSrv.Close()
	if _, err := runtime.Services().Providers.Add(ctx, &providerv1.AddRequest{Spec: "custom", Name: "standin", BaseUrl: modelSrv.URL + "/v1"}); err != nil {
		t.Fatalf("add provider: %v", err)
	}
	fallbacks := "agent.fallback_providers"
	openPage(fallbacks, "set-pick-"+fallbacks)
	click("set-pick-" + fallbacks)
	waitFor("multi picker", func() bool { return has("picker-save") && has("picker-custom") })
	typeIn("picker-custom", "standin:alpha-1")
	click("picker-custom-save")
	waitFor("first selected", func() bool { return has("pick-sel-rm-0") })
	typeIn("picker-custom", "standin:beta-2")
	click("picker-custom-save")
	waitFor("second selected", func() bool { return has("pick-sel-up-1") })
	click("pick-sel-up-1")
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "config_07b_multi_picker.png")
	h.Advance(6 * time.Second) // let toasts clear the dialog footer
	click("picker-save")
	waitFor("fallback list saved", func() bool {
		if has("settings-picker-dialog") || !has("set-reset-"+fallbacks) {
			return false
		}
		v := stored(fallbacks)
		a, b := strings.Index(v, "standin:beta-2"), strings.Index(v, "standin:alpha-1")
		return a >= 0 && b > a
	})
	click("set-pick-" + fallbacks)
	waitFor("reopened multi picker", func() bool { return has("pick-sel-rm-0") && has("pick-sel-rm-1") })
	click("pick-sel-rm-0")
	waitFor("one removed", func() bool { return has("pick-sel-rm-0") && !has("pick-sel-rm-1") })
	h.Advance(6 * time.Second)
	click("picker-save")
	waitFor("fallback list trimmed", func() bool {
		if has("settings-picker-dialog") {
			return false
		}
		v := stored(fallbacks)
		return strings.Contains(v, "standin:alpha-1") && !strings.Contains(v, "standin:beta-2")
	})
	if _, err := cfg.Set(ctx, &configv1.SetRequest{Key: fallbacks, Value: "null"}); err != nil {
		t.Fatalf("reset %s: %v", fallbacks, err)
	}
	if _, err := runtime.Services().Providers.Remove(ctx, &providerv1.RemoveRequest{Provider: "standin"}); err != nil {
		t.Fatalf("remove standin provider: %v", err)
	}
	h.Advance(6 * time.Second)

	// Prompt size per client.
	openPage("agent.prompt.personality", "prompt-surface")
	waitFor("prompt size", func() bool { return hasText("Tool schemas") })
	show("prompt-surface")
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "config_08_prompt_size.png")

	// Environment: set and remove a key.
	openEnv := func() {
		t.Helper()
		click("hdr-search")
		h.Type("Settings")
		h.Press("enter")
		h.Advance(100 * time.Millisecond)
		nodes := h.Find(utility.Query{Text: "Environment"})
		if len(nodes) == 0 {
			t.Fatalf("Environment is missing from the settings tree")
		}
		h.Click(nodes[0])
		waitFor("environment page", func() bool { return has("env-filter") })
	}
	openEnv()
	// The .env file does not exist yet, so opening it creates it.
	click("env-edit-env")
	waitFor(".env editor", func() bool { return has("settings-raw-editor") })
	click("raw-cancel")
	waitFor("environment page again", func() bool { return !has("settings-raw-dialog") })
	savePNG(t, h, qaDir, "config_09_environment.png")
	typeIn("env-filter", "tavily")
	waitFor("TAVILY_API_KEY", func() bool { return has("env-set-TAVILY_API_KEY") })
	click("env-set-TAVILY_API_KEY")
	waitFor("variable dialog", func() bool { return has("env-var-value") })
	h.Type("tvly-0123456789abcdef0123")
	h.Advance(60 * time.Millisecond)
	savePNG(t, h, qaDir, "config_10_variable_dialog.png")
	click("env-var-save")
	waitFor("variable set", func() bool { return has("env-rm-TAVILY_API_KEY") })
	savePNG(t, h, qaDir, "config_11_variable_set.png")
	click("env-rm-TAVILY_API_KEY")
	waitFor("variable confirm", func() bool { return has("env-rm-confirm-confirm") })
	click("env-rm-confirm-confirm")
	waitFor("variable removed", func() bool { return !has("env-rm-TAVILY_API_KEY") && has("env-set-TAVILY_API_KEY") })

	// Raw YAML: a syntax error keeps the editor open, and reopening lists what is wrong with the file.
	files, err := cfg.Files(ctx, &configv1.FilesRequest{})
	if err != nil {
		t.Fatalf("Files: %v", err)
	}
	before, err := cfg.Read(ctx, &configv1.ReadRequest{Path: files.GetOwn()})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if _, err := cfg.Write(ctx, &configv1.WriteRequest{Path: files.GetOwn(), Text: "no_such_section:\n  key: 1\n"}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	click("env-check")
	waitFor("diagnostics", func() bool { return hasText("no_such_section") })
	savePNG(t, h, qaDir, "config_12_problems.png")
	click("ws-sys-config")
	click("cfg-raw-yaml")
	waitFor("raw editor", func() bool { return has("settings-raw-editor") })
	savePNG(t, h, qaDir, "config_13_raw_notes.png")
	click("settings-raw-editor")
	h.Press("ctrl+end")
	h.Type("broken: [")
	h.Advance(60 * time.Millisecond)
	click("raw-save")
	waitFor("syntax error", func() bool { return hasText("YAML is invalid") && has("settings-raw-dialog") })
	savePNG(t, h, qaDir, "config_14_raw_error.png")
	click("raw-cancel")

	// Raw YAML that lowers a protection asks first.
	if _, err := cfg.Write(ctx, &configv1.WriteRequest{Path: files.GetOwn(), Text: "approvals:\n"}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	click("cfg-raw-yaml")
	waitFor("raw editor", func() bool { return has("settings-raw-editor") && !hasText("YAML is invalid") })
	click("settings-raw-editor")
	h.Press("ctrl+end")
	h.Type("  mode: 'off'")
	h.Advance(20 * time.Second) // let toasts clear the footer
	click("raw-save")
	waitFor("consent", func() bool { return has("settings-consent-dialog-confirm") })
	savePNG(t, h, qaDir, "config_15_raw_consent.png")
	click("settings-consent-dialog-confirm")
	waitFor("raw file saved", func() bool { return !has("settings-raw-dialog") })
	if v := stored("approvals.mode"); v != "off" && v != "'off'" && v != "\"off\"" {
		t.Fatalf("approvals.mode = %s", v)
	}
	if _, err := cfg.Write(ctx, &configv1.WriteRequest{Path: files.GetOwn(), Text: before.GetText()}); err != nil {
		t.Fatalf("restore: %v", err)
	}

	// 80x24.
	click("ws-sys-env")
	waitFor("environment page", func() bool { return has("env-filter") })
	h.Advance(30 * time.Second)
	h.Resize(style.Size{W: 80, H: 24})
	waitFor("environment page", func() bool { return has("env-filter") })
	savePNG(t, h, qaDir, "config_16_environment_80x24.png")
	show("env-filter")
	savePNG(t, h, qaDir, "config_17_variables_80x24.png")
	click("hdr-search")
	h.Type("Settings")
	h.Press("enter")
	waitFor("compact settings", func() bool { return has("settings-search") })
	openPage("language.use", "lang-open")
	show("lang-open")
	savePNG(t, h, qaDir, "config_18_general_80x24.png")
	click("lang-open")
	waitFor("language list", func() bool { return has("lang-use-de") })
	savePNG(t, h, qaDir, "config_19_languages_80x24.png")
	click("lang-close")
	openPage("peers.list", "set-table-peers.list")
	click("set-table-peers.list")
	waitFor("peer list", func() bool { return has("set-table-add") })
	click("set-table-add")
	waitFor("peer form", func() bool { return has("set-field-url") })
	savePNG(t, h, qaDir, "config_20_table_form_80x24.png")
	click("set-table-form-cancel")
	click("set-table-done")
	openPage("agent.prompt.personality", "prompt-surface")
	waitFor("prompt size", func() bool { return hasText("Tool schemas") })
	show("prompt-surface")
	savePNG(t, h, qaDir, "config_21_prompt_size_80x24.png")
}
