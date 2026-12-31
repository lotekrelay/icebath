package system_test

import (
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/system"
)

// TestSettingsFollowTheirPage goes to a setting of each page that has some, changes it from the keyboard, and reads it back from the server.
func TestSettingsFollowTheirPage(t *testing.T) {
	for size, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(size, func(t *testing.T) {
			var nav shell.Nav
			aside := component.View(func(c *state.Ctx) element.Node {
				nav = state.Use(c, shell.Current)
				return component.Text("Something else")
			})
			o.Places = []shell.Place{
				{ID: "aside", Title: "Aside", Letter: "a", Pages: []shell.Page{{ID: "aside", Title: "Aside", View: func(shell.Visit) element.Node { return aside() }}}},
				system.Place()}
			r := harness.Start(t, o)
			r.See("Something else")
			for _, s := range []struct{ page, key string }{
				{"Health", "diagnostics.watch"}, {"Logs", "monitoring.export.metrics"}, {"Storage", "sessions.auto_prune"}, {"Storage", "disk_cleanup.enabled"},
				{"Programs", "packages.allow_lazy_installs"}, {"Updates", "updates.check"}, {"Backups", "backup.mend"},
			} {
				read := func() *configv1.Setting {
					got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(background(t), &configv1.GetRequest{Key: s.key})
					if err != nil {
						t.Fatal(err)
					}
					return got.GetSetting()
				}
				before := read()
				landed := true
				r.Act(func() { landed = nav.Setting(s.key) })
				if !landed {
					t.Fatalf("No page answers for the setting %s.", s.key)
				}
				r.See(before.GetTitle())
				r.Until(s.page+" in the header", func() bool { return strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], s.page) })
				r.Until("the setting's switch to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "switch") })
				r.Shot("settings-" + strings.ToLower(s.page) + "-" + size)
				r.Keys("space")
				r.Until("the server to hold the other value of "+s.key, func() bool { return read().GetValue() != before.GetValue() })
				r.Act(func() { nav.Go("aside") })
				r.See("Something else")
			}
		})
	}
}

// TestNoSectionIsLost holds the place to every settings section of its services.
func TestNoSectionIsLost(t *testing.T) {
	registry, err := shell.New(system.Place())
	if err != nil {
		t.Fatal(err)
	}
	for section, id := range map[string]string{
		"doctor": "health", "status": "health", "debug": "health", "diagnostics": "health", "logging": "logs", "monitoring": "logs", "langfuse": "logs",
		"disk_cleanup": "storage", "server": "connection", "webapp": "connection",
		"packages": "programs", "packages_downloads": "programs", "packages_path": "programs", "updates": "updates", "uninstall": "updates", "backup": "backups", "migrate": "backups",
	} {
		if page, ok := registry.Area(section + ".x"); !ok || page.ID != id {
			t.Errorf("The section %s is not on the page %s.", section, id)
		}
	}
	// Chat has the rest of the sessions' settings, so Storage claims its keys one by one.
	for _, key := range []string{"auto_prune", "retention_days", "auto_prune_ask_after", "min_interval_hours", "vacuum_after_prune", "min_vacuum_interval_days", "store", "max_export_messages"} {
		if page, ok := registry.Area("sessions." + key); !ok || page.ID != "storage" {
			t.Errorf("The setting sessions.%s is not on the page storage.", key)
		}
	}
	if page, ok := registry.Area("sessions.max_live_sessions"); ok {
		t.Errorf("The page %s claims a setting of Chat.", page.ID)
	}
}
