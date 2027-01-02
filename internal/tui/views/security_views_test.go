package views

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	vaultv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func secIsolateEnv(t *testing.T) string {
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
	t.Setenv("BW_SESSION", "")
	t.Setenv("OP_SERVICE_ACCOUNT_TOKEN", "")
	return home
}

func TestSecVaultFieldPlaceholder(t *testing.T) {
	cases := []struct {
		name      string
		field     *vaultv1.Field
		want      string
		forbidSub string
	}{
		{
			name:      "password ignores never-shown-again prose",
			field:     &vaultv1.Field{Key: "password", Title: "Password", About: "Stored encrypted and never shown again."},
			want:      "Enter password...",
			forbidSub: "never shown again",
		},
		{
			name:      "otp_secret ignores never-shown-again prose",
			field:     &vaultv1.Field{Key: "otp_secret", Title: "Authenticator key", About: "Stored encrypted and never shown again."},
			want:      "Enter authenticator key...",
			forbidSub: "never shown again",
		},
		{
			name:      "card number with stored encrypted prefix",
			field:     &vaultv1.Field{Key: "number", Title: "Card number", About: "Stored encrypted and never shown again."},
			want:      "Enter card number...",
			forbidSub: "never shown again",
		},
		{
			name:      "field with trailing never shown again sentence",
			field:     &vaultv1.Field{Key: "cvc", Title: "Security code", About: "3 or 4 digits on the card. Never shown again."},
			want:      "3 or 4 digits on the card",
			forbidSub: "never shown again",
		},
		{
			name:  "normal label field",
			field: &vaultv1.Field{Key: "label", Title: "Name", About: "Display name"},
			want:  "e.g. GitHub work account",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := secVaultFieldPlaceholder(tc.field)
			if got != tc.want {
				t.Errorf("secVaultFieldPlaceholder = %q, want %q", got, tc.want)
			}
			if tc.forbidSub != "" && strings.Contains(strings.ToLower(got), tc.forbidSub) {
				t.Errorf("placeholder %q leaked forbidden text %q", got, tc.forbidSub)
			}
		})
	}
}

func TestSecSecretRefusal(t *testing.T) {
	if got := secretRefusal(nil, ""); got != "Secret source rejected these settings." {
		t.Fatalf("nil refusal = %q", got)
	}
	got := secretRefusal(&secretsv1.Refusal{Text: "Token expired.", Remedy: "Generate a new token."}, "")
	if got != "Token expired. Generate a new token." {
		t.Fatalf("refusal with remedy = %q", got)
	}
	got2 := secretRefusal(&secretsv1.Refusal{Text: "Bad path."}, "Check vault name.")
	if got2 != "Bad path. Check vault name." {
		t.Fatalf("refusal with fallback remedy = %q", got2)
	}
}

func TestSecurityViewZeroRemountVaultUnlockAndEgress(t *testing.T) {
	secIsolateEnv(t)

	// Stub bw CLI so Bitwarden appears installed and locked, then unlocks cleanly when called with canonical "bitwarden".
	bin := t.TempDir()
	bwStub := "#!/bin/sh\nif [ \"$1\" = \"unlock\" ]; then\n  echo \"bw-qa-session-token\"\n  exit 0\nfi\necho '[]'\n"
	if err := os.WriteFile(filepath.Join(bin, "bw"), []byte(bwStub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "profiles", "default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "profiles", "default", "config.yaml"), []byte("vault:\n  key_storage: file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	var noticeMu sync.Mutex
	var notices []string
	noticeCount := func() int {
		noticeMu.Lock()
		defer noticeMu.Unlock()
		return len(notices)
	}
	lastNotice := func() string {
		noticeMu.Lock()
		defer noticeMu.Unlock()
		if len(notices) == 0 {
			return ""
		}
		return notices[len(notices)-1]
	}
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		vp := state.Use(c, app.Viewport)
		return SecurityView(SecurityViewProps{
			Runtime:    runtime,
			Viewport:   vp,
			InitialSec: "audit",
			OnNotice: func(msg string) {
				noticeMu.Lock()
				notices = append(notices, msg)
				noticeMu.Unlock()
			},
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
		return len(h.Find(utility.Query{Text: "Security guidance"})) > 0 &&
			len(h.Find(utility.Query{Text: "Code scan"})) > 0
	}, 15*time.Second)

	// Verify old wording is gone.
	if len(h.Find(utility.Query{Text: "Write protection"})) > 0 {
		t.Fatal("audit view still renders legacy 'Write protection' label")
	}
	if len(h.Find(utility.Query{Text: "File scan"})) > 0 {
		t.Fatal("audit view still renders legacy 'File scan' label")
	}

	// P0-5: Switch Code scan to Text, enter code, resize across 104 cols, verify draft survives (no remount).
	h.Click(h.Get(utility.Query{ID: "sec-scan-mode-text"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "sec-scan-text"})) > 0 }, 5*time.Second)
	h.Click(h.Get(utility.Query{ID: "sec-scan-text"}))
	h.Type("const x = eval(userInput)")
	h.Advance(60 * time.Millisecond)

	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "sec-scan-text"})) == 0 || len(h.Find(utility.Query{Text: "eval(userInput)"})) == 0 {
		t.Fatal("Code scan Text mode or draft was wiped when resizing across 104 cols")
	}
	h.Resize(style.Size{W: 144, H: 44})
	h.Advance(80 * time.Millisecond)

	// P0-2 & P1 #16: Switch to Vault, verify no Lock button while locked, unlock Bitwarden using canonical "bitwarden" name.
	h.Click(h.Get(utility.Query{ID: "sec-vault"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Vault key"})) > 0 }, 10*time.Second)
	if len(h.Find(utility.Query{Text: "Saved logins, cards, and addresses appear here"})) == 0 {
		t.Fatal("expected updated plain-English empty Vault text")
	}
	if len(h.Find(utility.Query{ID: "vault-lock"})) > 0 {
		t.Fatal("Lock button rendered when 0 external password managers are unlocked")
	}
	// Per-source unlock button for Bitwarden must exist when stub bw is installed & locked.
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "vault-unlock-src-bitwarden"})) > 0 }, 10*time.Second)
	h.Click(h.Get(utility.Query{ID: "vault-unlock-src-bitwarden"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "vault-unlock-pass"})) > 0 }, 5*time.Second)
	h.Click(h.Get(utility.Query{ID: "vault-unlock-pass"}))
	h.Type("master-pass-123")
	h.Advance(60 * time.Millisecond)
	// Cancel must clear passphrase; reopen & unlock cleanly.
	h.Click(h.Get(utility.Query{ID: "vault-unlock-cancel"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "vault-unlock-dialog"})) == 0 }, 5*time.Second)

	h.Click(h.Get(utility.Query{ID: "vault-unlock-src-bitwarden"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "vault-unlock-pass"})) > 0 }, 5*time.Second)
	h.Click(h.Get(utility.Query{ID: "vault-unlock-pass"}))
	h.Type("master-pass-123")
	h.Advance(60 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "vault-unlock-submit"}))
	// Must unlock without "No enabled and installed password manager named Bitwarden." error!
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "vault-unlock-dialog"})) == 0 &&
			len(h.Find(utility.Query{ID: "vault-lock-src-bitwarden"})) > 0
	}, 15*time.Second)
	if len(h.Find(utility.Query{ID: "vault-lock"})) == 0 {
		t.Fatal("expected top-level Lock button once Bitwarden is unlocked")
	}
	// Lock Bitwarden back.
	h.Click(h.Get(utility.Query{ID: "vault-lock-src-bitwarden"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "vault-unlock-src-bitwarden"})) > 0 }, 15*time.Second)

	// P0-1: Check Egress proxy section wording, setup dialog controls, and Turn stream consumption.
	h.Click(h.Get(utility.Query{ID: "sec-egress"}))
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Keeps real API keys out of Docker sandboxes"})) > 0
	}, 10*time.Second)
	if len(h.Find(utility.Query{ID: "egress-setup-on"})) == 0 {
		t.Fatal("expected egress-setup-on button on Egress proxy section")
	}
	h.Click(h.Get(utility.Query{ID: "egress-setup-on"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "egress-setup-dialog"})) > 0 }, 5*time.Second)
	if len(h.Find(utility.Query{ID: "egress-setup-port"})) == 0 || len(h.Find(utility.Query{ID: "egress-setup-src"})) == 0 {
		t.Fatal("Egress setup dialog missing port or credential source controls")
	}
	// Run Turn with TurnRequest{On: false} via toggle or Run setup (Stopped: true) and verify stream completes with server TurnDone (not context canceled).
	h.Click(h.Get(utility.Query{ID: "egress-setup-cancel"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "egress-setup-dialog"})) == 0 }, 5*time.Second)
	// Also test EgressService.Turn(On: false) stream end-to-end on the UI toggle or directly verify no premature cancel.
	if svcs := runtime.Services(); svcs != nil && svcs.Egress != nil {
		noticesBefore := noticeCount()
		h.Click(h.Get(utility.Query{ID: "egress-setup-on"}))
		h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "egress-setup-dialog"})) > 0 }, 5*time.Second)
		h.Click(h.Get(utility.Query{ID: "egress-setup-submit"}))
		// Wait for Turn stream to finish and emit a TurnDone notice (could fail due to no network/docker, which is expected — must NOT be "context canceled").
		h.WaitFor(func() bool { return noticeCount() > noticesBefore }, 30*time.Second)
		got := lastNotice()
		if strings.Contains(strings.ToLower(got), "context canceled") {
			t.Fatalf("Egress Turn stream was canceled prematurely: %q", got)
		}
	}
}

func TestSecUXHelpers(t *testing.T) {
	resp := &approvalsv1.ListResponse{
		SessionChoices: []*approvalsv1.ModeChoice{
			{Value: "manual", Title: "Always"},
			{Value: "off", Title: "Never"},
		},
	}
	if got := secApprovalModeLabel("manual", resp); got != "Always" {
		t.Fatalf("secApprovalModeLabel(manual) = %q, want Always", got)
	}
	if got := secApprovalModeLabel("off", resp); got != "Never" {
		t.Fatalf("secApprovalModeLabel(off) = %q, want Never", got)
	}
	if got := secApprovalModeLabel("smart", nil); got != "Smart" {
		t.Fatalf("secApprovalModeLabel(smart) = %q, want Smart", got)
	}

	meta := secVaultItemMeta(&vaultv1.Item{Handle: "vault_b61ce9ca2037", Kind: "login", Source: "icebath vault"})
	if strings.Contains(meta, "vault_") {
		t.Fatalf("secVaultItemMeta leaked opaque handle: %q", meta)
	}
	if meta != "Login · icebath vault" {
		t.Fatalf("secVaultItemMeta = %q, want Login · icebath vault", meta)
	}

	if got := secVaultCleanFieldTitle("Signs in with"); got != "Sign-in method" {
		t.Fatalf("secVaultCleanFieldTitle = %q", got)
	}
	if !secVaultIsMultiline(&vaultv1.Field{Key: "notes"}) || !secVaultIsMultiline(&vaultv1.Field{Key: "address"}) {
		t.Fatal("expected notes and address vault fields to be multiline")
	}
	if got := secVaultCleanKeychainMsg("Keychain: System keychain is unreachable from this session: Dial unix /nonexistent: connect: no such file or directory."); strings.Contains(got, "Dial unix") {
		t.Fatalf("secVaultCleanKeychainMsg leaked dial error: %q", got)
	}
	if got := secCleanSecretProse("Runs a command on the computer icebath runs on."); !strings.Contains(got, "on the server host") {
		t.Fatalf("secCleanSecretProse = %q", got)
	}
	desc := secSecretSourceDesc(&secretsv1.Source{
		Lacks: "No variables are configured yet.",
		Facts: []*secretsv1.Fact{
			{Label: "Program", Value: "/tmp/op, []"},
			{Label: "Override existing", Value: "On"},
			{Label: "Cache", Value: "5 minutes"},
		},
	})
	if desc != "No variables are configured yet." {
		t.Fatalf("secSecretSourceDesc = %q, want concise lacks message", desc)
	}
	readyDesc := secSecretSourceDesc(&secretsv1.Source{
		Facts: []*secretsv1.Fact{
			{Label: "Signed in as", Value: "[]"},
			{Label: "Override existing", Value: "On"},
			{Label: "Account", Value: "The account op uses by default"},
		},
	})
	if readyDesc != "Account: Default op account" {
		t.Fatalf("secSecretSourceDesc(ready) = %q, want Account: Default op account", readyDesc)
	}
}
