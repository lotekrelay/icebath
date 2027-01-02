package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	linesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lines/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

type libraryQA struct {
	t   *testing.T
	h   *utility.Harness
	dir string
}

func renderLibraryQA(t *testing.T, runtime *rt.Runtime, size style.Size) libraryQA {
	t.Helper()
	dir := os.Getenv("ICEBATH_QA_DIR")
	if dir == "" {
		dir = filepath.Join(t.TempDir(), "qa")
	}
	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  size,
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile: app.ProfileTrueColor,
				MouseSGR:     true,
				UnicodeCore:  true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)
	return libraryQA{t: t, h: h, dir: dir}
}

func (q libraryQA) has(id string) bool   { return len(q.h.Find(utility.Query{ID: id})) > 0 }
func (q libraryQA) shows(s string) bool  { return len(q.h.Find(utility.Query{Text: s})) > 0 }
func (q libraryQA) click(id string)      { q.t.Helper(); clickID(q.t, q.h, id) }
func (q libraryQA) fill(id, text string) { q.t.Helper(); q.click(id); q.h.Type(text) }

func (q libraryQA) wait(what string, cond func() bool) {
	q.t.Helper()
	q.h.WaitFor(cond, 8*time.Second)
	if !cond() {
		savePNG(q.t, q.h, q.dir, "library_failed.png")
		q.t.Fatalf("timed out waiting for %s", what)
	}
	q.h.Advance(80 * time.Millisecond)
}

func (q libraryQA) palette(query, dialog string) {
	q.t.Helper()
	q.h.Press("ctrl+k")
	q.wait("palette", func() bool { return q.has("command-palette-search") })
	q.h.Type(query)
	q.h.Press("enter")
	q.wait(dialog, func() bool { return q.has(dialog) })
}

// TestQALibraryLists adds, edits and removes a model alias, a quick command and a personality.
func TestQALibraryLists(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	agent := runtime.Services().Agent
	if _, err := runtime.Services().Providers.Add(ctx, &providerv1.AddRequest{Spec: "openai"}); err != nil {
		t.Fatalf("Add provider: %v", err)
	}
	q := renderLibraryQA(t, runtime, style.Size{W: 144, H: 44})

	// Model alias: the server's refusal is shown, then the alias is saved, edited and removed.
	q.palette("Model aliases", "library-dialog")
	q.wait("empty aliases", func() bool { return q.shows("No model aliases") })
	savePNG(t, q.h, q.dir, "library_01_aliases_empty.png")
	q.click("library-add")
	q.wait("alias form", func() bool { return q.has("library-model") })
	q.h.Type("fast")
	q.click("library-form-save")
	q.wait("server refusal", func() bool { return q.shows("requires a model") })
	savePNG(t, q.h, q.dir, "library_02_alias_form_error.png")
	q.fill("library-model", "gpt-5-mini")
	q.click("library-provider")
	q.h.Advance(80 * time.Millisecond)
	savePNG(t, q.h, q.dir, "library_02b_provider_select.png")
	q.h.Press("down")
	q.h.Press("enter")
	q.fill("library-api-key", "sk-test-123")
	q.click("library-form-save")
	q.wait("saved alias", func() bool { return q.has("library-edit-fast") })
	savePNG(t, q.h, q.dir, "library_03_aliases.png")

	q.click("library-add")
	q.wait("alias form", func() bool { return q.has("library-model") })
	q.h.Type("fast")
	q.click("library-form-save")
	q.wait("duplicate name", func() bool { return q.shows("already exists") })
	q.h.Press("esc")
	q.wait("list after Esc", func() bool { return q.has("library-dialog") })

	q.click("library-edit-fast")
	q.wait("edit form", func() bool { return q.has("library-base-url") })
	savePNG(t, q.h, q.dir, "library_04_alias_edit.png")
	q.fill("library-base-url", "https://example.com/v1")
	q.click("library-form-save")
	q.wait("edited alias", func() bool { return q.has("library-dialog") && q.shows("https://example.com/v1") })
	aliases, err := agent.Aliases(ctx, &agentv1.AliasesRequest{})
	if err != nil || len(aliases.GetAliases()) != 1 {
		t.Fatalf("Aliases: %v, %v", aliases, err)
	}
	if a := aliases.GetAliases()[0]; a.GetModel() != "gpt-5-mini" || a.GetProvider() != "openai" || a.GetBaseUrl() != "https://example.com/v1" {
		t.Fatalf("saved alias = %v", a)
	} else if !a.GetHasApiKey() && !q.shows("API key cleared for fast") {
		t.Fatalf("the server cleared the API key and nothing says so")
	}
	// Save a new API key on the updated endpoint, then explicitly clear it via the Clear saved API key checkbox.
	q.click("library-edit-fast")
	q.wait("edit for key", func() bool { return q.has("library-api-key") })
	q.fill("library-api-key", "sk-new-456")
	q.click("library-form-save")
	q.wait("re-saved key", func() bool { return q.has("library-dialog") && q.shows("API key") })
	q.click("library-edit-fast")
	q.wait("clear key toggle", func() bool { return q.has("library-clear-key") })
	q.click("library-clear-key")
	q.click("library-form-save")
	q.wait("cleared API key notice", func() bool { return q.has("library-dialog") && q.shows("API key cleared for fast") })
	if cleared, err := agent.Aliases(ctx, &agentv1.AliasesRequest{}); err != nil || len(cleared.GetAliases()) != 1 || cleared.GetAliases()[0].GetHasApiKey() {
		t.Fatalf("API key was not cleared: %v, %v", cleared, err)
	}
	q.click("library-rm-fast")
	q.wait("confirm", func() bool { return q.has("library-rm-confirm") })
	savePNG(t, q.h, q.dir, "library_05_remove_confirm.png")
	q.click("library-rm-confirm-confirm")
	q.wait("alias removed", func() bool { return q.has("library-dialog") && !q.has("library-edit-fast") })

	// Quick command: saved for both kinds and offered as a slash command.
	q.click("library-tab-commands")
	q.click("library-add")
	q.wait("command form", func() bool { return q.has("library-command") })
	q.h.Type("gs")
	q.fill("library-command", "git status --short")
	q.fill("library-description", "Short status")
	savePNG(t, q.h, q.dir, "library_06_command_form.png")
	q.click("library-form-save")
	q.wait("saved command", func() bool { return q.has("library-edit-gs") })
	q.click("library-add")
	q.wait("command form", func() bool { return q.has("library-command") })
	q.h.Type("hh")
	q.click("library-kind-alias")
	q.fill("library-command", "/help")
	q.click("library-form-save")
	q.wait("saved slash command", func() bool { return q.has("library-edit-hh") })
	q.wait("slash list refresh", func() bool {
		for _, cmd := range runtime.ShellStore.Get().SlashCommands {
			if cmd.GetName() == "gs" {
				return true
			}
		}
		return false
	})
	savePNG(t, q.h, q.dir, "library_07_commands.png")
	q.click("library-rm-gs")
	q.click("library-rm-confirm-confirm")
	q.wait("command removed", func() bool { return q.has("library-edit-hh") && !q.has("library-edit-gs") })

	// Personality, opened on its own tab.
	q.h.Press("esc")
	q.wait("dialog to close", func() bool { return !q.has("library-dialog") })
	q.palette("Personalities", "library-dialog")
	q.wait("empty personalities", func() bool { return q.shows("No personalities") })
	q.click("library-add")
	q.wait("personality form", func() bool { return q.has("library-prompt") })
	q.h.Type("calm")
	q.fill("library-description", "Quiet and direct")
	q.fill("library-prompt", "Answer in plain words.")
	q.fill("library-tone", "warm")
	savePNG(t, q.h, q.dir, "library_08_personality_form.png")
	q.click("library-form-save")
	q.wait("saved personality", func() bool { return q.has("library-edit-calm") })
	savePNG(t, q.h, q.dir, "library_09_personalities.png")
	q.click("library-edit-calm")
	q.wait("edit form", func() bool { return q.has("library-style") })
	q.fill("library-style", "short sentences")
	q.click("library-form-save")
	q.wait("edited personality", func() bool { return q.has("library-dialog") && q.shows("short sentences") })
	people, err := agent.Personalities(ctx, &agentv1.PersonalitiesRequest{})
	if err != nil || len(people.GetPersonalities()) != 1 || people.GetPersonalities()[0].GetSystemPrompt() != "Answer in plain words." {
		t.Fatalf("Personalities: %v, %v", people, err)
	}
	q.click("library-rm-calm")
	q.click("library-rm-confirm-confirm")
	q.wait("personality removed", func() bool { return q.shows("No personalities") })
}

// TestQALibraryShell runs, stops, approves and lists shell commands, with and without a session.
func TestQALibraryShell(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	q := renderLibraryQA(t, runtime, style.Size{W: 144, H: 44})

	q.palette("Run shell command", "shell-line-dialog")
	savePNG(t, q.h, q.dir, "library_10_shell_empty.png")
	q.h.Type("echo without session")
	q.h.Press("enter")
	q.wait("run without a session", func() bool { return q.has("shell-line-show-0") })
	q.h.Press("esc")
	q.wait("dialog to close", func() bool { return !q.has("shell-line-dialog") })

	folder := t.TempDir()
	made, err := runtime.Services().Sessions.Create(ctx, &sessionsv1.CreateRequest{Directory: folder, Title: "shell-commands"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := made.GetSession().GetId()
	runtime.OpenSession(sid)
	q.wait("live session", func() bool { return runtime.SessionStore.Get().Live })

	q.palette("Run shell command", "shell-line-dialog")
	q.h.Type("for i in 1 2 3; do echo line $i; done")
	q.click("shell-line-run")
	q.wait("first command", func() bool { return q.has("shell-line-show-0") && q.shows("exit 0") })
	q.fill("shell-line-input", "ls missing-file")
	q.h.Press("enter")
	q.wait("failed command", func() bool { return q.has("shell-line-show-1") })
	savePNG(t, q.h, q.dir, "library_11_shell_history.png")
	q.click("shell-line-show-0")
	q.wait("older output", func() bool { return q.shows("line 3") })

	// A running command shows its output so far and can be stopped.
	q.fill("shell-line-input", "echo started; sleep 60")
	q.h.Press("enter")
	q.wait("live output", func() bool { return q.has("shell-line-stop") && q.has("shell-line-output") })
	savePNG(t, q.h, q.dir, "library_12_shell_running.png")
	q.click("shell-line-stop")
	q.wait("stopped command", func() bool { return q.has("shell-line-show-2") && q.shows("stopped") })

	// A dangerous command waits for an approval inside the dialog.
	victim := filepath.Join(folder, "victim")
	if err := os.Mkdir(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	for i, btn := range []string{"shell-line-deny", "shell-line-allow"} {
		q.fill("shell-line-input", "rm -rf ./victim")
		q.h.Press("enter")
		q.wait("approval", func() bool { return q.has(btn) })
		if i == 0 {
			savePNG(t, q.h, q.dir, "library_13_shell_approval.png")
		}
		q.click(btn)
		q.wait("answered command", func() bool { return q.has("shell-line-run") })
		_, statErr := os.Stat(victim)
		if denied := i == 0; denied != (statErr == nil) {
			t.Fatalf("after %s: stat = %v", btn, statErr)
		}
		if i == 0 {
			savePNG(t, q.h, q.dir, "library_14_shell_denied.png")
		}
	}

	// The server kept the session's commands, and a new dialog lists them.
	q.wait("kept commands", func() bool {
		resp, err := runtime.Services().Lines.List(ctx, &linesv1.ListRequest{SessionId: sid})
		return err == nil && len(resp.GetLines()) == 4
	})
	q.h.Press("esc")
	q.wait("dialog to close", func() bool { return !q.has("shell-line-dialog") })
	q.palette("Run shell command", "shell-line-dialog")
	q.wait("history", func() bool { return q.has("shell-line-show-3") })
}

// TestQALibraryCompact captures the dialogs at 80x24.
func TestQALibraryCompact(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	agent := runtime.Services().Agent
	if _, err := runtime.Services().Providers.Add(ctx, &providerv1.AddRequest{Spec: "openai"}); err != nil {
		t.Fatalf("Add provider: %v", err)
	}
	for _, a := range []*agentv1.ModelAlias{{Name: "fast", Model: "gpt-5-mini", Provider: "openai"}, {Name: "local", Model: "qwen3-coder", BaseUrl: "http://127.0.0.1:8080/v1"}} {
		if _, err := agent.SaveAlias(ctx, &agentv1.SaveAliasRequest{Alias: a}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := agent.SaveQuickCommand(ctx, &agentv1.SaveQuickCommandRequest{Command: &agentv1.QuickCommand{Name: "gs", Type: "exec", Command: "git status --short"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.SavePersonality(ctx, &agentv1.SavePersonalityRequest{Personality: &agentv1.Personality{Name: "calm", Tone: "warm", SystemPrompt: "Answer in plain words."}}); err != nil {
		t.Fatal(err)
	}
	q := renderLibraryQA(t, runtime, style.Size{W: 80, H: 24})

	q.palette("Model aliases", "library-dialog")
	q.wait("aliases", func() bool { return q.has("library-edit-fast") })
	savePNG(t, q.h, q.dir, "library_20_aliases_80x24.png")
	q.click("library-edit-fast")
	q.wait("form", func() bool { return q.has("library-model") })
	savePNG(t, q.h, q.dir, "library_21_alias_form_80x24.png")
	q.h.Press("esc")
	q.click("library-tab-commands")
	q.wait("commands", func() bool { return q.has("library-edit-gs") })
	savePNG(t, q.h, q.dir, "library_22_commands_80x24.png")
	q.click("library-tab-personalities")
	q.wait("personalities", func() bool { return q.has("library-edit-calm") })
	savePNG(t, q.h, q.dir, "library_23_personalities_80x24.png")
	q.click("library-edit-calm")
	q.wait("form", func() bool { return q.has("library-prompt") })
	savePNG(t, q.h, q.dir, "library_24_personality_form_80x24.png")
	q.h.Press("esc")
	q.wait("list", func() bool { return q.has("library-dialog") })
	q.h.Press("esc")
	q.wait("dialog to close", func() bool { return !q.has("library-dialog") })

	q.palette("Run shell command", "shell-line-dialog")
	q.h.Type("ls -la")
	q.h.Press("enter")
	q.wait("command", func() bool { return q.has("shell-line-show-0") })
	savePNG(t, q.h, q.dir, "library_25_shell_80x24.png")
}
