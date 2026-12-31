package safety_test

import (
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/safety"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// guarded are the settings of this place that were found to guard the person before the server marked any, by reading what each does. One the
// server does not mark would change without a word.
var guarded = []string{
	"approvals.mode",
	"approvals.deny",
	"approvals.destructive_slash_confirm",
	"approvals.smart_policy",
	"approvals.denial_breaker_threshold",
	"approvals.cron_mode",
	"approvals.single_query_mode",
	"approvals.unattended_mode",
	"approvals.transport",
	"approvals.transport_fallback",
	"approvals.transport_beside",
	"approvals.transport_kinds",
	"approvals.transport_lasting",
	"approvals.approvers",
	"approvals.approvers_only",
	"auxiliary.approval.provider",
	"auxiliary.approval.model",
	"pause.interrupt",
	"pause.chats",
	"terminal.home_mode",
	"terminal.sudo_password",
	"terminal.env_passthrough",
	"terminal.client_env_passthrough",
	"terminal.credential_files",
	"terminal.hosted_tenant",
	"terminal.container_program",
	"terminal.docker.image",
	"terminal.docker.network",
	"terminal.docker.mount_cwd_to_workspace",
	"terminal.docker.volumes",
	"terminal.docker.forward_env",
	"terminal.docker.env",
	"terminal.docker.run_as_host_user",
	"terminal.docker.image_pinned",
	"terminal.docker.shared_container_key",
	"terminal.docker.extra_args",
	"terminal.singularity.image",
	"terminal.modal.image",
	"terminal.vercel_sandbox.image",
	"terminal.daytona.image",
	"terminal.daytona.api_url",
	"terminal.ssh.host",
	"terminal.ssh.user",
	"security.audit_interval",
	"security.notify",
	"security.skip",
	"security_guidance.enabled",
	"security_guidance.mode",
	"security_guidance.repeat",
	"security_guidance.rules_off",
	"security_guidance.max_size",
	"osv.endpoint",
	"osv.cache_ttl",
	"proxy.enabled",
	"proxy.enforce_on_docker",
	"proxy.allow_env_fallback",
	"proxy.extra_allowed_hosts",
	"proxy.upstream_deny_cidrs",
	"secrets.preserve_existing",
	"secrets.command.command",
	"secrets.command.override_existing",
	"secrets.onepassword.override_existing",
	"secrets.onepassword.binary_path",
	"secrets.bitwarden.override_existing",
	"secrets.bitwarden.encrypted_cache.enabled",
}

// opening is the place with a way to open a setting, as a search hit and a command do.
func opening(t *testing.T, o harness.Options) (*harness.Rig, func(key string)) {
	var nav shell.Nav
	aside := component.View(func(c *state.Ctx) element.Node {
		nav = state.Use(c, shell.Current)
		return component.Text("Something else")
	})
	o.Places = []shell.Place{{ID: "aside", Title: "Aside", Letter: "a", Pages: []shell.Page{{ID: "aside", Title: "Aside", View: func(shell.Visit) element.Node { return aside() }}}}, safety.Place()}
	r := harness.Start(t, o)
	r.See("Something else")
	return r, func(key string) {
		settle(r)
		r.Act(func() { nav.Setting(key) })
		r.Until("a list with the keyboard on "+key, func() bool { return r.Focused() != nil && !r.Shows("Loading") })
		r.Advance(200 * time.Millisecond)
	}
}

// TestNoProtectionGoesByOneKey goes through every setting of Safety whose change the server says takes a protection away. Space and Enter on it
// change nothing on the server. A switch asks in the server's words when it takes the protection away, Esc keeps it, y changes it, and
// turning it back asks nothing.
func TestNoProtectionGoesByOneKey(t *testing.T) {
	r, open := opening(t, harness.Options{})
	registry, err := shell.New(safety.Place())
	if err != nil {
		t.Fatal(err)
	}
	listed, err := configv1connect.NewConfigServiceClient(r.Conn).List(background(t), &configv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	marked := map[string]bool{}
	all, switches := 0, 0
	for _, x := range listed.GetSettings() {
		key := x.GetKey()
		if _, here := registry.Area(key); !here || x.GetInternal() || x.GetEntryOf() != "" {
			continue
		}
		all++
		if x.GetConsent() == "" {
			continue
		}
		marked[key] = true
		if x.GetCustom() || x.GetLocked() != "" {
			t.Logf("%s is changed by its own service.", key)
			continue
		}
		// What a key may do at once is to give a protection back, which on an open setting only a switch does.
		for _, press := range []string{"space", "enter"} {
			open(key)
			r.Keys(press)
			r.Advance(150 * time.Millisecond)
			now := setting(t, r.Conn, key)
			if now == x.GetValue() {
				continue
			}
			if lost := map[configv1.ConsentWhen]string{configv1.ConsentWhen_CONSENT_WHEN_ON: "true", configv1.ConsentWhen_CONSENT_WHEN_OFF: "false"}[x.GetConsentWhen()]; lost == "" || now == lost {
				t.Errorf("%s on %s changed it from %s to %s.", press, key, x.GetValue(), now)
			}
			set(t, r.Conn, key, x.GetValue())
		}
		if x.GetKind() != configv1.Kind_KIND_TOGGLE || key == "proxy.enabled" {
			continue // Hiding the keys needs Docker, and the page's own test says so.
		}
		switches++
		safe, bare := "false", "true"
		if x.GetConsentWhen() == configv1.ConsentWhen_CONSENT_WHEN_OFF {
			safe, bare = bare, safe
		}
		set(t, r.Conn, key, safe)
		// The form reads a change made elsewhere a moment later, and Space turns what it shows.
		at := func(value string) {
			r.See("▆▆▆▆ " + map[string]string{"true": "On", "false": "Off"}[value])
		}
		words := strings.Join(strings.Fields(x.GetConsent())[:4], " ")
		open(key)
		at(safe)
		question(r, "space", words)
		r.Keys("esc")
		r.Until("the question to go", func() bool { return !asking(r) })
		if now := setting(t, r.Conn, key); now != safe {
			t.Errorf("Esc changed %s to %s.", key, now)
		}
		open(key)
		at(safe)
		agree(r, "space", words)
		r.Until("the change of "+key, func() bool { return setting(t, r.Conn, key) == bare })
		open(key)
		at(bare)
		r.Keys("space")
		r.Until(key+" to be safe again without a question", func() bool {
			if asking(r) {
				t.Fatalf("Giving the protection of %s back asks:\n%s", key, r.Text())
			}
			return setting(t, r.Conn, key) == safe
		})
	}
	for _, key := range guarded {
		if !marked[key] {
			t.Errorf("The server does not mark %s.", key)
		}
	}
	t.Logf("Of %d settings %d ask in the server's words, %d of them switches.", all, len(marked), switches)
}

func TestSettingsTabs(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r := start(t, o)
			for _, on := range []struct{ page, digit, shows, file string }{
				{"Approvals", "5", "Emergency stop", "approvals"}, {"Where commands run", "3", "Sandbox", "sandbox"}, {"Security check", "3", "Security audit", "security"},
				{"Key proxy", "3", "Key proxy", "egress"}, {"API key sources", "2", "Secret stores", "secrets"},
			} {
				r.Go(on.page)
				tab(r, on.digit, on.shows)
				r.Until("the settings", func() bool { return r.Focused() != nil && !r.Shows("Loading") })
				r.Advance(300 * time.Millisecond)
				r.Shot("settings-" + on.file + "-" + name)
			}
		})
	}
}

// TestASettingIsAskedAbout looks at the question.
func TestASettingIsAskedAbout(t *testing.T) {
	r, open := opening(t, harness.Options{Prepare: func(_ string, conn link.Conn) { set(t, conn, "pause.interrupt", "true") }})
	open("pause.interrupt")
	question(r, "space", "Pausing icebath")
	r.See("Pausing icebath then lets the replies and runs under way go on.")
	r.Shot("settings-question")
	r.Keys("enter")
	r.Until("the question to go", func() bool { return !asking(r) })
	if setting(t, r.Conn, "pause.interrupt") != "true" {
		t.Fatal("Enter changed it.")
	}
}
