package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func TestQASecurity(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	// Keep the vault away from the real system keychain.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")

	// A stub op program makes 1Password count as installed.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "op"), []byte("#!/bin/sh\necho '[]'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "profiles", "default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "profiles", "default", "config.yaml"), []byte("vault:\n  key_storage: keychain\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	// A session with approved commands feeds the suggestions and the session approval mode.
	const approved = `{"output":"done","exit_code":0,"approval":"Command required approval (flagged) and was approved by the user."}`
	imported, err := runtime.Services().Sessions.Import(ctx, &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{
		Session: &sessionsv1.Session{Title: "restart-services"},
		Messages: []*sessionsv1.Message{
			{Time: timestamppb.Now(), Role: sessionsv1.Role_ROLE_USER, Text: "Restart the containers"},
			{Time: timestamppb.Now(), Role: sessionsv1.Role_ROLE_ASSISTANT, ToolCalls: []*sessionsv1.ToolCall{
				{Id: "c1", Name: "terminal", Arguments: `{"command":"docker restart web"}`},
				{Id: "c2", Name: "terminal", Arguments: `{"command":"docker restart db"}`},
			}},
			{Time: timestamppb.Now(), Role: sessionsv1.Role_ROLE_TOOL, ToolCallId: "c1", ToolName: "terminal", Text: approved},
			{Time: timestamppb.Now(), Role: sessionsv1.Role_ROLE_TOOL, ToolCallId: "c2", ToolName: "terminal", Text: approved},
			{Time: timestamppb.Now(), Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "Done."},
		},
	}}})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	sess, err := runtime.Services().Sessions.List(ctx, &sessionsv1.ListRequest{})
	if err != nil || len(sess.GetSessions()) == 0 {
		t.Fatalf("List sessions after import %v: %v %v", imported, sess, err)
	}
	runtime.OpenSession(sess.GetSessions()[0].GetId())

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

	has := func(q utility.Query) bool { return len(h.Find(q)) > 0 }
	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for !has(utility.Query{Text: want}) {
			if time.Now().After(deadline) {
				savePNG(t, h, qaDir, "sec_failed.png")
				t.Fatalf("%q did not appear", want)
			}
			time.Sleep(20 * time.Millisecond)
			h.Advance(20 * time.Millisecond)
		}
		h.Advance(80 * time.Millisecond)
	}
	// settle lets toasts expire so they do not cover controls.
	settle := func() { h.Advance(5 * time.Second) }
	waitGone := func(id string) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for has(utility.Query{ID: id}) {
			if time.Now().After(deadline) {
				savePNG(t, h, qaDir, "sec_failed.png")
				t.Fatalf("%s is still open", id)
			}
			time.Sleep(20 * time.Millisecond)
			h.Advance(20 * time.Millisecond)
		}
		h.Advance(80 * time.Millisecond)
	}
	typeInto := func(id, text string) {
		t.Helper()
		clickID(t, h, id)
		h.Press("end")
		h.Press("ctrl+u")
		h.Type(text)
		h.Advance(40 * time.Millisecond)
	}
	pick := func(label string) {
		t.Helper()
		waitText(label)
		found := h.Find(utility.Query{Text: label})
		h.Click(found[len(found)-1])
		h.Advance(80 * time.Millisecond)
	}
	open := func(query, text string) {
		t.Helper()
		clickID(t, h, "hdr-search")
		h.Type(query)
		h.Press("enter")
		waitText(text)
	}

	// Approvals: session mode (with widening confirm), allowlist, edit, suggestions, blocked commands.
	open("Approvals", "Current session")
	clickID(t, h, "appr-session-mode")
	savePNG(t, h, qaDir, "sec_01_session_mode.png")
	pick("Never")
	clickID(t, h, "appr-session-off-confirm-confirm")
	waitText("Session approval mode: Never")
	settle()
	typeInto("appr-add-input", "git status")
	clickID(t, h, "appr-add-btn")
	clickID(t, h, "appr-allow-confirm-confirm")
	waitText("1 pattern")
	clickID(t, h, "appr-edit-0")
	typeInto("appr-edit-input", "git log")
	savePNG(t, h, qaDir, "sec_02_edit_pattern.png")
	clickID(t, h, "appr-edit-save")
	clickID(t, h, "appr-change-confirm-confirm")
	waitGone("appr-edit-dialog")
	waitText("git log")
	clickID(t, h, "appr-suggest")
	waitText("approved 2 times")
	settle()
	savePNG(t, h, qaDir, "sec_03_suggestions.png")
	scrollClick := func(id string) {
		t.Helper()
		h.WaitFor(func() bool { return has(utility.Query{ID: id}) }, 8*time.Second)
		h.Act(func() { h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center) })
		h.Advance(150 * time.Millisecond)
		clickID(t, h, id)
	}
	scrollClick("appr-sug-allow-0")
	clickID(t, h, "appr-allow-confirm-confirm")
	waitText("2 patterns")
	settle()
	scrollClick("appr-deny-input")
	h.Press("end")
	h.Press("ctrl+u")
	h.Type("rm -rf /")
	h.Advance(40 * time.Millisecond)
	scrollClick("appr-deny-btn")
	waitText("rm -rf /")
	settle()
	savePNG(t, h, qaDir, "sec_04_approvals.png")
	scrollClick("appr-deny-rm-0")
	clickID(t, h, "appr-deny-rm-confirm-0-confirm")
	waitGone("appr-deny-rm-0")
	settle()

	// Security audit: Settings -> Security / Audit (Audit | Guardrails).
	clickID(t, h, "set-leaf-security.audit")
	risky := filepath.Join(t.TempDir(), "risky.js")
	if err := os.WriteFile(risky, []byte("const v = eval(input)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	clickID(t, h, "audit-tabs-guardrails")
	waitText("Security guidance")
	clickID(t, h, "audit-tabs-audit")
	waitText("Code scan")
	scrollClick("sec-scan-input")
	typeInto("sec-scan-input", risky)
	scrollClick("sec-scan-btn")
	waitText("eval() executes")
	savePNG(t, h, qaDir, "sec_05_scan.png")
	scrollClick("sec-scan-mode-text")
	if has(utility.Query{Text: "eval() executes"}) {
		t.Fatal("the file's findings stay after switching to text")
	}
	scrollClick("sec-scan-text")
	h.Paste("import pickle\ndata = pickle.loads(blob)\n")
	scrollClick("sec-scan-btn")
	waitText("No dangerous code patterns matched the text")
	typeInto("sec-scan-input", "load.py")
	scrollClick("sec-scan-btn")
	waitText("Python pickle")
	savePNG(t, h, qaDir, "sec_05b_scan_text.png")
	scrollClick("sec-scan-mode-file")
	waitGone("sec-scan-text")

	// Vault: Settings -> Security / Vault.
	clickID(t, h, "set-leaf-security.vault")
	waitText("Vault key")
	scrollClick("vault-src-onepassword")
	waitText("1Password is off")
	waitGone("vault-unlock-src-onepassword")
	settle()
	scrollClick("vault-src-onepassword")
	waitText("1Password is in use")
	settle()
	savePNG(t, h, qaDir, "sec_06_vault_empty.png")
	scrollClick("vault-key-file")
	waitText("Use a file for the vault key?")
	savePNG(t, h, qaDir, "sec_07_vault_key_confirm.png")
	clickID(t, h, "vault-key-confirm-confirm")
	waitText("Use keychain")
	settle()
	scrollClick("vault-key-keychain")
	clickID(t, h, "vault-key-confirm-confirm")
	time.Sleep(300 * time.Millisecond)
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "sec_07b_vault_key_refused.png")
	waitText("Use keychain")
	settle()
	scrollClick("vault-add")
	waitText("Step 1 of 3")
	clickID(t, h, "vault-add-submit")
	waitText("Name is required.")
	typeInto("vault-add-label", "GitHub work")
	typeInto("vault-add-origin", "github.com")
	savePNG(t, h, qaDir, "sec_08_vault_add_1.png")
	clickID(t, h, "vault-add-submit")
	waitText("Step 2 of 3")
	clickID(t, h, "vault-add-identifier_type")
	pick("Username")
	clickID(t, h, "vault-add-submit")
	waitText("Step 3 of 3")
	typeInto("vault-add-identifier", "octocat")
	typeInto("vault-add-password", "hunter2secret")
	typeInto("vault-add-otp_secret", "JBSWY3DPEHPK3PXP")
	if has(utility.Query{Text: "hunter2secret"}) {
		t.Fatal("the password is shown while typing")
	}
	savePNG(t, h, qaDir, "sec_09_vault_add_3.png")
	clickID(t, h, "vault-add-submit")
	waitText("https://")
	if has(utility.Query{Text: "••••"}) {
		t.Fatal("the password is kept after a refused save")
	}
	savePNG(t, h, qaDir, "sec_09b_vault_add_refused.png")
	clickID(t, h, "vault-add-back")
	clickID(t, h, "vault-add-back")
	typeInto("vault-add-origin", "https://github.com")
	clickID(t, h, "vault-add-submit")
	clickID(t, h, "vault-add-submit")
	waitText("Step 3 of 3")
	typeInto("vault-add-password", "hunter2secret")
	typeInto("vault-add-otp_secret", "JBSWY3DPEHPK3PXP")
	clickID(t, h, "vault-add-submit")
	waitGone("vault-add-dialog")
	waitText("1 item")
	if has(utility.Query{Text: "1 items"}) {
		t.Fatal("plural grammar bug: rendered '1 items'")
	}
	settle()
	typeInto("vault-search", "no-such-vault-entry")
	waitText("No vault items match")
	typeInto("vault-search", "")
	waitText("GitHub work")
	settle()
	savePNG(t, h, qaDir, "sec_10_vault_item.png")
	waitText("Edit")
	editEls := h.Find(utility.Query{Text: "Edit"})
	h.Act(func() { editEls[len(editEls)-1].ScrollIntoView(style.Center) })
	h.Advance(150 * time.Millisecond)
	pick("Edit")
	waitText("Authenticator key")
	waitText("Username")
	clickID(t, h, "vault-item-edit-label")
	typeInto("vault-item-input", "GitHub personal")
	savePNG(t, h, qaDir, "sec_11_vault_edit.png")
	clickID(t, h, "vault-item-save")
	waitGone("vault-item-input")
	waitText("GitHub personal")
	settle()
	clickID(t, h, "vault-item-clear-otp_secret")
	waitText("Clear authenticator key?")
	clickID(t, h, "vault-item-clear-confirm-confirm")
	waitText("Not set")
	settle()
	savePNG(t, h, qaDir, "sec_12_vault_item_dialog.png")
	clickID(t, h, "vault-item-close")
	waitGone("vault-item-dialog")
	settle()

	// Secret sources: Settings -> Security / Credentials.
	clickID(t, h, "set-leaf-security.credentials")
	waitText("1Password")
	scrollClick("secsrc-setup-onepassword-more")
	savePNG(t, h, qaDir, "sec_13_source_menu.png")
	pick("Add variable")
	typeInto("secsrc-bind-var", "OPENAI_API_KEY")
	typeInto("secsrc-bind-ref", "op://Private/OpenAI/credential")
	savePNG(t, h, qaDir, "sec_14_bind.png")
	clickID(t, h, "secsrc-bind-save")
	waitText("1Password variables")
	settle()
	scrollClick("secsrc-edit-onepassword-OPENAI_API_KEY")
	typeInto("secsrc-bind-var", "OPENAI_KEY")
	typeInto("secsrc-bind-ref", "op://Work/OpenAI/credential")
	clickID(t, h, "secsrc-bind-save")
	waitText("op://Work/OpenAI/credential")
	settle()
	savePNG(t, h, qaDir, "sec_15_secrets.png")
	scrollClick("secsrc-unbind-onepassword-OPENAI_KEY")
	clickID(t, h, "secsrc-unbind-confirm-confirm")
	waitGone("secsrc-unbind-onepassword-OPENAI_KEY")
	settle()

	scrollClick("secsrc-setup-onepassword")
	waitText("Service account token")
	savePNG(t, h, qaDir, "sec_16_setup_onepassword.png")
	clickID(t, h, "secsrc-setup-cancel")
	scrollClick("secsrc-setup-command")
	waitText("Set up Custom command")
	clickID(t, h, "secsrc-setup-submit")
	waitText("is required.")
	typeInto("secsrc-field-secrets.command.command", "printf 'QA_TOKEN=abc123\\n'")
	savePNG(t, h, qaDir, "sec_17_setup_command.png")
	clickID(t, h, "secsrc-setup-submit")
	waitText("fills 1 variable")
	savePNG(t, h, qaDir, "sec_18_setup_done.png")
	clickID(t, h, "secsrc-setup-done")
	scrollClick("secsrc-setup-command-more")
	pick("Preview load")
	waitText("Apply now")
	savePNG(t, h, qaDir, "sec_19_preview.png")
	clickID(t, h, "secsrc-preview-apply")
	waitText("Applied to this profile")
	savePNG(t, h, qaDir, "sec_20_preview_applied.png")
	clickID(t, h, "secsrc-preview-close")

	// A token saved without verification, then removed.
	scrollClick("secsrc-setup-bitwarden-more")
	pick("Save token")
	typeInto("secsrc-token-input", "0.qa-token")
	savePNG(t, h, qaDir, "sec_21_token.png")
	clickID(t, h, "secsrc-token-verify")
	clickID(t, h, "secsrc-token-save")
	waitGone("secsrc-token-dialog")
	waitText("Saved Bitwarden token")
	settle()
	scrollClick("secsrc-setup-bitwarden-more")
	pick("Remove token")
	waitText("Remove Bitwarden token?")
	clickID(t, h, "secsrc-forget-confirm-confirm")
	waitText("Removed the Bitwarden token")
	settle()
	scrollClick("secsrc-setup-bitwarden-more")
	pick("Move down")
	waitText("Stores are asked in this order")
	savePNG(t, h, qaDir, "sec_22_reordered.png")

	// Compact size.
	h.Resize(style.Size{W: 80, H: 24})
	settle()
	savePNG(t, h, qaDir, "sec_30_secrets_80x24.png")
	scrollClick("secsrc-setup-onepassword")
	waitText("Service account token")
	savePNG(t, h, qaDir, "sec_31_setup_80x24.png")
	clickID(t, h, "secsrc-setup-cancel")
	open("Vault", "1 item")
	savePNG(t, h, qaDir, "sec_32_vault_80x24.png")
	scrollClick("vault-add")
	clickID(t, h, "vault-add-kind")
	pick("Card")
	typeInto("vault-add-label", "Visa")
	typeInto("vault-add-origin", "https://shop.example")
	clickID(t, h, "vault-add-submit")
	waitText("Card number")
	savePNG(t, h, qaDir, "sec_32b_vault_add_80x24.png")
	clickID(t, h, "vault-add-dialog-close")
	waitGone("vault-add-dialog")
	waitText("Edit")
	editEls = h.Find(utility.Query{Text: "Edit"})
	h.Act(func() { editEls[len(editEls)-1].ScrollIntoView(style.Center) })
	h.Advance(150 * time.Millisecond)
	pick("Edit")
	waitText("Sign-in method")
	savePNG(t, h, qaDir, "sec_33_vault_item_80x24.png")
	clickID(t, h, "vault-item-close")
	open("Approvals", "Current session")
	savePNG(t, h, qaDir, "sec_34_approvals_80x24.png")
	h.Wheel(style.Point{X: 40, Y: 16}, style.Point{Y: 14})
	h.Advance(300 * time.Millisecond)
	savePNG(t, h, qaDir, "sec_34b_allowlist_80x24.png")
	open("Audit", "Code scan")
	savePNG(t, h, qaDir, "sec_35_audit_80x24.png")
	h.Act(func() { h.Get(utility.Query{ID: "sec-scan-mode-text"}).ScrollIntoView(style.Center) })
	h.Advance(150 * time.Millisecond)
	clickID(t, h, "sec-scan-mode-text")
	savePNG(t, h, qaDir, "sec_36_scan_text_80x24.png")
}
