package models_test

import (
	"slices"
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/matrix/component"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/models"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// asks is a page of another place that sends the person to a setting, with the key of each setting on a button.
func asks(keys ...string) shell.Place {
	view := component.View(func(c *state.Ctx) element.Node {
		nav := state.Use(c, shell.Current)
		var all []ui.Command
		for _, key := range keys {
			all = append(all, ui.Can(key, "", func() { nav.Setting(key) }))
		}
		return ui.Buttons(false, all...)
	})
	return shell.Place{ID: "asks", Title: "Asks", Letter: "k", Pages: []shell.Page{{ID: "asks", Title: "Asks", View: func(shell.Visit) element.Node { return view() }}}}
}

func TestSettingsAreOnThePageOfTheirOwner(t *testing.T) {
	for _, one := range []struct {
		page, tab          string // The page, and the key of its Settings tab.
		key, title, header string
		asked, askedTitle  string // A setting another page sends the person to.
	}{
		{"Providers", "5", "credentials.adopt_external", "Borrow program sign-ins", "Providers", "codex_app.sandbox", "Sandbox"},
		{"On this computer", "4", "llamacpp.enabled", "Autostart", "On this computer", "llamacpp.models_max", "Loaded model limit"},
		{"Share with other apps", "3", "signin_proxy.address", "Address", "Share with other apps", "relay.address", "Address"},
	} {
		for size, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
			t.Run(one.page+"/"+size, func(t *testing.T) {
				program(t)
				o.Places = []shell.Place{models.Place(), asks(one.asked)}
				r := harness.Start(t, o)
				before := setting(t, r.Conn, one.key)
				r.Go(one.page)
				r.See("Settings")
				r.Keys(one.tab)
				r.See("Filter ")
				r.Keys("/")
				r.Type(one.key)
				r.Until("the setting "+one.title, func() bool {
					hosts := r.Find(utility.Query{Role: "option"})
					return len(hosts) == 1 && strings.HasPrefix(hosts[0].Label(), one.title)
				})
				r.Shot("settings-" + strings.ReplaceAll(strings.ToLower(one.page), " ", "-") + "-" + size)
				r.Keys("enter") // The search opens what it found, ready to edit.
				role := "textbox"
				if before == "true" || before == "false" {
					role = "switch"
				}
				r.Until("the "+role, func() bool { return strings.HasPrefix(r.Focus(), role) })
				if role == "switch" {
					r.Keys("space")
				} else {
					r.Keys("end", "ctrl+u")
					r.Type("127.0.0.1:18653")
					r.Keys("enter")
				}
				r.Until("the new value on the server", func() bool { return setting(t, r.Conn, one.key) != before })

				r.Go("Asks")
				r.TabTo("button", one.asked)
				r.Keys("enter")
				r.Until("the page of "+one.asked, func() bool { return strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], one.header) })
				r.See(one.askedTitle)
				if size == "wide" {
					r.Until("the setting to be selected", func() bool {
						hosts := r.Find(utility.Query{Role: "option"})
						for _, host := range hosts {
							if strings.HasPrefix(host.Label(), one.askedTitle) {
								return true
							}
						}
						return false
					})
				}
				r.Shot("setting-asked-" + strings.ReplaceAll(strings.ToLower(one.page), " ", "-") + "-" + size)
			})
		}
	}
}

// TestNoSettingOfThePlaceIsLeftOver goes through the sections of the server that name something of this place.
func TestNoSettingOfThePlaceIsLeftOver(t *testing.T) {
	r := start(t, harness.Options{})
	registry, err := shell.New(models.Place())
	if err != nil {
		t.Fatal(err)
	}
	all, err := configv1connect.NewConfigServiceClient(r.Conn).List(background(t), &configv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	mine := map[string]string{"providers": "providers", "models": "providers", "credentials": "providers", "tokenizers": "providers", "codex_app": "providers", "llamacpp": "local-models",
		"relay": "relay", "signin_proxy": "relay"}
	for section := range mine {
		if !slices.ContainsFunc(all.GetSections(), func(s *configv1.Section) bool { return s.GetKey() == section }) {
			t.Errorf("The server has no section %s.", section)
		}
	}
	for _, key := range []string{"agent.provider", "agent.model", "agent.fallback_providers"} {
		if page, ok := registry.Area(key); !ok || page.ID != "providers" || !slices.ContainsFunc(all.GetSettings(), func(s *configv1.Setting) bool { return s.GetKey() == key }) {
			t.Errorf("The setting %s should be on the page of the providers.", key)
		}
	}
	if page, ok := registry.Area("agent.max_turns"); ok {
		t.Errorf("The rest of the agent's settings belongs to Settings, not to %s.", page.ID)
	}
	for _, s := range all.GetSettings() {
		section, _, _ := strings.Cut(s.GetKey(), ".")
		want := mine[section]
		if domain := s.GetDomain().GetDomain(); domain == "model" || domain == "models" {
			want = "providers"
			if page, ok := registry.Target(domain); !ok || page.ID != want {
				t.Errorf("No page of this place manages the domain %s of %s.", domain, s.GetKey())
			}
		}
		page, ok := registry.Area(s.GetKey())
		switch {
		case want != "" && (!ok || page.ID != want) && mine[section] != "":
			t.Errorf("%s belongs to the page %s.", s.GetKey(), want)
		case want == "" && ok && !strings.HasPrefix(s.GetKey(), "agent."):
			t.Errorf("%s is claimed by the page %s.", s.GetKey(), page.ID)
		}
	}
}

func TestAModelIsCorrected(t *testing.T) {
	m := harness.NewModel(t)
	var name string
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { name = connected(t, conn, m.URL, "Lab server", rightKey) }})
	limits := func() []*providerv1.Limit {
		all, err := providerv1connect.NewProviderServiceClient(r.Conn).Limits(background(t), &providerv1.LimitsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return all.GetLimits()
	}
	r.See("Lab server")
	r.Keys("4")
	r.See("No overrides")
	r.Keys("a")
	r.See("Every model of Lab server")
	r.Keys("down", "enter")
	r.Until("the fields", func() bool { return r.Focus() == "listbox Overrides" })
	r.Shot("overrides-fields-small")
	r.Keys("enter")
	r.Until("the field", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
	r.Type("many")
	r.Keys("enter")
	r.See("whole number")
	r.Shot("overrides-refused-small")
	for range len("many") {
		r.Keys("backspace")
	}
	r.Type("65536")
	r.Keys("enter")
	r.Until("the context window on the server", func() bool {
		all := limits()
		return len(all) == 1 && all[0].GetContextWindow() == 65536 && all[0].GetProvider() == name && all[0].GetModel() == "model-a"
	})
	r.Until("the fields again", func() bool { return r.Focus() == "listbox Overrides" })
	r.Keys("home", "down", "enter")
	r.Until("a switch on the server", func() bool { all := limits(); return len(all) == 1 && all[0].Tools != nil && all[0].GetTools() })
	r.Keys("esc")
	r.See("2 set")
	r.Until("the overrides to have the keyboard", func() bool { return r.Focus() == "listbox Model overrides" })
	r.Shot("overrides-small")
	r.Keys("d")
	r.See("Remove the overrides of model-a?")
	r.Keys("y")
	r.Until("no override on the server", func() bool { return len(limits()) == 0 })
	r.See("No overrides")
}
