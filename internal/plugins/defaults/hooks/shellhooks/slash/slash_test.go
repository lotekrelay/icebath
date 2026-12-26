package slash

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lotekrelay/icebath/v2/internal/config"
	"github.com/lotekrelay/icebath/v2/internal/hooks"
	hooksconfig "github.com/lotekrelay/icebath/v2/internal/hooks/config"
	shellconfig "github.com/lotekrelay/icebath/v2/internal/plugins/defaults/hooks/shellhooks/config"
	shellhooks "github.com/lotekrelay/icebath/v2/internal/plugins/defaults/hooks/shellhooks/hooks"
	"github.com/lotekrelay/icebath/v2/internal/plugins/defaults/hooks/shellhooks/server"
	iceserver "github.com/lotekrelay/icebath/v2/internal/server"
	"github.com/lotekrelay/icebath/v2/internal/slash"
	"github.com/lotekrelay/icebath/v2/internal/terminal"
	"github.com/lotekrelay/icebath/v2/internal/tools"
	webconfig "github.com/lotekrelay/icebath/v2/internal/web/config"
)

// settingsOf returns default profile settings in a fresh settings folder with hook settings registered.
func settingsOf(t *testing.T) *config.Config {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv(config.ManagedDirEnv, filepath.Join(dir, "managed"))
	t.Setenv(config.ManagedSystemEnv, "")
	t.Setenv("ICEBATH_ACCEPT_HOOKS", "")
	os.Unsetenv("ICEBATH_ACCEPT_HOOKS")
	cfg := config.New(dir)
	hooksconfig.Register(cfg)
	shellconfig.Register(cfg)
	if err := cfg.Load(); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Use("default"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cfg.Close() })
	return cfg.In("default")
}

// served returns /hooks commands for a fresh settings folder with HooksService behind them, and the default profile's settings.
func served(t *testing.T) (commands, *config.Config) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv(config.ManagedDirEnv, filepath.Join(dir, "managed"))
	t.Setenv(config.ManagedSystemEnv, "")
	t.Setenv("ICEBATH_ACCEPT_HOOKS", "")
	os.Unsetenv("ICEBATH_ACCEPT_HOOKS")
	cfg := config.New(dir)
	hooksconfig.Register(cfg)
	shellconfig.Register(cfg)
	webconfig.Register(cfg, func(*config.Config, string) []config.Option { return nil })
	term := terminal.New(cfg, nil)
	shell := shellhooks.Register(&hooks.Registry{}, nil, term)
	verbs := server.Register(&iceserver.Registry{}, cfg, shell, nil, nil)
	t.Cleanup(func() {
		_ = shell.Close()
		_ = term.Close()
		cfg.Close()
	})
	if err := cfg.Load(); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Use("default"); err != nil {
		t.Fatal(err)
	}
	return commands{verbs: verbs}, cfg.In("default")
}

// TestAddingAndRevokingNameTheCommandsThatFollow verifies that /hooks add says which /hooks allow approves the hook it added, and that
// /hooks revoke under automatic approval says which /hooks command turns automatic approval off.
func TestAddingAndRevokingNameTheCommandsThatFollow(t *testing.T) {
	c, settings := served(t)
	ctx := context.Background()
	run := func(argument string) (string, error) {
		return c.hooks(ctx, &slash.Call{Platform: "tui", Config: settings, Argument: argument})
	}
	said, err := run("add post_tool_call 'echo hello'")
	if err != nil || !strings.HasSuffix(said, "Approve it with /hooks allow post_tool_call 'echo hello' before it runs.") ||
		strings.Contains(said, shellhooks.WaitApproval) {
		t.Errorf("/hooks add post_tool_call 'echo hello' = %q, %v, want the /hooks allow command without repeating approval text", said, err)
	}
	if _, err := run("allow post_tool_call 'echo hello'"); err != nil {
		t.Fatal(err)
	}
	if err := settings.Set(shellconfig.AutoAccept, true); err != nil {
		t.Fatal(err)
	}
	said, err = run("revoke 'echo hello'")
	if err != nil || !strings.HasSuffix(said, "Run /hooks auto-accept off to turn automatic approval off.") ||
		strings.Contains(said, server.AutoAcceptStop) {
		t.Errorf("/hooks revoke 'echo hello' under automatic approval = %q, %v, want /hooks auto-accept off without repeating guidance", said, err)
	}
}

// unproven is the guard a caller who may not lower a protection carries in these tests.
const unproven = "icebath cannot verify that you started this client."

// TestACallerWhoMayNotLowerAProtectionTurnsNoHookSettingOn verifies that /hooks auto-accept and /hooks folders leave settings off for
// guarded callers (tools.GuardOf), while turning them off and inspecting status remain allowed and a local client user can enable them.
func TestACallerWhoMayNotLowerAProtectionTurnsNoHookSettingOn(t *testing.T) {
	settings := settingsOf(t)
	c := commands{}
	ctx := context.Background()
	run := func(ctx context.Context, argument string) (string, error) {
		return c.hooks(ctx, &slash.Call{Platform: "tui", Config: settings, Argument: argument})
	}
	guarded := tools.WithGuard(ctx, unproven)
	for verb, setting := range map[string]struct {
		key, refusal string
	}{
		"auto-accept": {shellconfig.AutoAccept, "Cannot enable automatic hook approval here."},
		"folders":     {shellconfig.Folders, "Cannot enable hook folders here."},
	} {
		if said, err := run(ctx, verb+" off"); err != nil || settings.GetBool(setting.key) {
			t.Fatalf("/hooks %s off at an icebath client = %q, %v, %s %v", verb, said, err, setting.key, settings.GetBool(setting.key))
		}
		words := []string{verb + " on", strings.ToUpper(verb) + " ON", verb + " yes", verb + " true", verb + " toggle", verb}
		if verb == "auto-accept" {
			words = append(words, "auto_accept on")
		}
		for _, argument := range words {
			said, err := run(guarded, argument)
			if err == nil || !strings.Contains(err.Error(), setting.refusal) || !strings.Contains(err.Error(), unproven) {
				t.Errorf("/hooks %s from a client icebath cannot verify = %q, %v, want it refused with the guard", argument, said, err)
			}
			if settings.GetBool(setting.key) {
				t.Fatalf("/hooks %s from a client icebath cannot verify turned %s on", argument, setting.key)
			}
		}
		for _, argument := range []string{verb + " status", verb + " show", verb + " off"} {
			if said, err := run(guarded, argument); err != nil || settings.GetBool(setting.key) {
				t.Errorf("/hooks %s from a client icebath cannot verify = %q, %v, %s %v, want it answered and left off", argument, said,
					err, setting.key, settings.GetBool(setting.key))
			}
		}
		if said, err := run(ctx, verb+" on"); err != nil || !settings.GetBool(setting.key) {
			t.Errorf("/hooks %s on at an icebath client = %q, %v, %s %v, want it on", verb, said, err, setting.key, settings.GetBool(setting.key))
		}
		if said, err := run(guarded, verb+" off"); err != nil || settings.GetBool(setting.key) {
			t.Errorf("/hooks %s off from a client icebath cannot verify = %q, %v, %s %v, want it off", verb, said, err, setting.key,
				settings.GetBool(setting.key))
		}
		if said, err := c.hooks(ctx, &slash.Call{Platform: "telegram", Config: settings, Argument: verb + " off"}); err != nil {
			t.Errorf("/hooks %s off from a chat app = %q, %v, want it answered", verb, said, err)
		}
	}
}

// TestEveryVerbThatLetsAHookRunIsGuarded verifies that each /hooks verb that adds, changes, approves or runs a hook, a hook folder or a
// webhook is refused, before it touches anything, to a caller who may not lower a protection and to anyone outside an icebath client.
func TestEveryVerbThatLetsAHookRunIsGuarded(t *testing.T) {
	settings := settingsOf(t)
	c := commands{}
	ctx := context.Background()
	guarded := tools.WithGuard(ctx, unproven)
	for argument, what := range map[string]string{
		"add pre_tool_call ~/hooks/check.sh":                         "add a hook",
		"add pre_tool_call ~/hooks/check.sh --allow":                 "add a hook",
		"edit pre_tool_call ~/hooks/check.sh --timeout 5":            "change a hook",
		"edit pre_tool_call ~/hooks/check.sh --event on_session_end": "change a hook",
		"allow pre_tool_call ~/hooks/check.sh":                       "approve a hook",
		"accept":                                                     "approve every hook",
		"test pre_tool_call":                                         "run a hook",
		"test pre_tool_call ~/hooks/check.sh --tool terminal":        "run a hook",
		"folder notify allow":                                        "approve a hook folder",
		"folder notify on":                                           "turn a hook folder on",
		"folder notify test":                                         "run a hook folder",
		"webhook add https://example.test/in post_tool_call":         "add a webhook",
		"add-webhook https://example.test/in post_tool_call":         "add a webhook",
		"webhook set team name Crew":                                 "change a webhook",
		"webhook test team":                                          "post to a webhook",
	} {
		said, err := c.hooks(guarded, &slash.Call{Platform: "tui", Config: settings, Argument: argument})
		if err == nil || !strings.Contains(err.Error(), "Cannot "+what+" here.") || !strings.Contains(err.Error(), unproven) {
			t.Errorf("/hooks %s from a client icebath cannot verify = %q, %v, want it refused with the guard", argument, said, err)
		}
		said, err = c.hooks(ctx, &slash.Call{Platform: "telegram", Config: settings, Argument: argument})
		if err == nil || !strings.Contains(err.Error(), "Only an icebath client can "+what+".") {
			t.Errorf("/hooks %s from a chat app = %q, %v, want it refused", argument, said, err)
		}
	}
	if said, err := c.hooks(ctx, &slash.Call{Platform: "tui", Config: settings, Argument: "help"}); err != nil ||
		!strings.Contains(said, "webhook set <webhook> <field> <value>") {
		t.Errorf("/hooks help = %q, %v, want every verb", said, err)
	}
	if said, err := c.hooks(ctx, &slash.Call{Platform: "tui", Config: settings, Argument: "nothing"}); err != nil ||
		!strings.Contains(said, "/hooks has no verb nothing") {
		t.Errorf("/hooks nothing = %q, %v, want the usage", said, err)
	}
}
