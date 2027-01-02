package engines

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	languagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	shellpathv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func TestSettingsMaskInviteLink(t *testing.T) {
	t.Parallel()
	link := "https://user:supersecret@host.example:7433/join?token=abc123"
	masked := setMaskInviteLink(link)
	if strings.Contains(masked, "supersecret") || strings.Contains(masked, "abc123") {
		t.Fatalf("masked invite link leaked credentials: %q", masked)
	}
	if !strings.Contains(masked, "host.example:7433") {
		t.Fatalf("masked invite link dropped host: %q", masked)
	}
}

func TestSettingsFormatLanguageEndonym(t *testing.T) {
	t.Parallel()
	// Duplicate endonym omitted.
	en := &languagesv1.Language{English: "English", Endonym: "English"}
	if got := setFormatLanguageEndonym(en); got != "" {
		t.Fatalf("duplicate endonym = %q, want empty", got)
	}
	// RTL endonym wrapped in Unicode RLI/PDI isolate marks so adjacent numbers stay ordered.
	ar := &languagesv1.Language{English: "Arabic", Endonym: "العربية", Rtl: true}
	got := setFormatLanguageEndonym(ar)
	if !strings.HasPrefix(got, "\u2067") || !strings.HasSuffix(got, "\u2069") {
		t.Fatalf("RTL endonym %q missing RLI/PDI isolates", got)
	}
	// LTR distinct endonym returned as-is.
	de := &languagesv1.Language{English: "German", Endonym: "Deutsch"}
	if got := setFormatLanguageEndonym(de); got != "Deutsch" {
		t.Fatalf("LTR endonym = %q, want Deutsch", got)
	}
}

func TestSettingsLooksSecretVar(t *testing.T) {
	t.Parallel()
	for _, secret := range []string{"OPENAI_API_KEY", "GH_TOKEN", "DB_PASSWORD", "WEBHOOK_SECRET", "BEARER_AUTH"} {
		if !setLooksSecretVar(secret) {
			t.Errorf("expected %q to be treated as secret", secret)
		}
	}
	for _, pub := range []string{"EDITOR", "HTTP_PROXY", "TZ", "NODE_ENV"} {
		if setLooksSecretVar(pub) {
			t.Errorf("expected %q not to be treated as secret", pub)
		}
	}
}

func TestSettingsVoiceRoutingAndErrors(t *testing.T) {
	t.Parallel()
	dlg, ok := setVoiceDialogForArg("stt")
	if !ok || dlg.Name != "services" || dlg.Kind != speechv1.Kind_KIND_RECOGNIZER {
		t.Fatalf("setVoiceDialogForArg(stt) = %+v, %v", dlg, ok)
	}
	for _, tc := range []struct {
		arg  string
		name string
		kind speechv1.Kind
	}{
		{"speech.tts", "services", speechv1.Kind_KIND_VOICE},
		{"speech.stt", "services", speechv1.Kind_KIND_RECOGNIZER},
		{"speech.live", "services", speechv1.Kind_KIND_TALKER},
		{"speech.wake", "wake", 0},
	} {
		got, ok := setVoiceDialogForArg(tc.arg)
		if !ok || got.Name != tc.name || got.Kind != tc.kind {
			t.Fatalf("setVoiceDialogForArg(%q) = %+v, %v; want name=%q kind=%v", tc.arg, got, ok, tc.name, tc.kind)
		}
	}
	if _, ok := setVoiceDialogForArg(""); ok {
		t.Fatal("empty arg should not open a voice dialog")
	}
	merged := setVoiceMergedErr(map[string]string{"wake": "mic offline", "services": "", "here": "audio unavailable"})
	if merged != "audio unavailable · mic offline" {
		t.Fatalf("setVoiceMergedErr = %q", merged)
	}
	if got := setVoiceEndReasonLabel(speechv1.EndReason_END_REASON_STOP_PHRASE); got != "stop phrase" {
		t.Fatalf("setVoiceEndReasonLabel = %q", got)
	}
	if got := setVoiceDedupeMeta("free", "recommended · free"); got != "free · recommended" {
		t.Fatalf("setVoiceDedupeMeta = %q, want free · recommended", got)
	}
	if !setVoiceRedundantCause("not installed", "faster-whisper is not installed") {
		t.Fatal("expected redundant cause to be detected")
	}
	if setVoiceRedundantCause("needs API key", "Audio device busy") {
		t.Fatal("unexpected redundant cause match")
	}
	if got := setVoiceSurfaceLabel("tui"); got != "Terminal" {
		t.Fatalf("setVoiceSurfaceLabel(tui) = %q, want Terminal", got)
	}
	if got := setVoiceSurfaceLabel("webapp"); got != "Browser" {
		t.Fatalf("setVoiceSurfaceLabel(webapp) = %q, want Browser", got)
	}
	if got := setCleanVoiceError("Voice mode could not send: Failed_precondition: icebath is not connected"); got != "Voice mode could not send: icebath is not connected" {
		t.Fatalf("setCleanVoiceError = %q", got)
	}
	if got := setVoiceCleanCLIHint("The wake word is off. Turn it on with /wake on."); strings.Contains(got, "/wake") {
		t.Fatalf("setVoiceCleanCLIHint still contains /wake: %q", got)
	}
}

func TestSettingsTableHelpers(t *testing.T) {
	t.Parallel()
	// Free-form table (len(fields) == 0) encodes scalar value cleanly.
	raw, err := setEntryWithResolvedEdits(nil, nil, map[string]string{"": "42"}, nil)
	if err != nil {
		t.Fatalf("free-form encode: %v", err)
	}
	if strings.TrimSpace(raw) != "42" {
		t.Fatalf("free-form encode = %q, want 42", raw)
	}
	// Sibling key matching for Picker.Beside inside table entries.
	fields := []*configv1.Setting{{Key: "model"}, {Key: "provider", CoveredBy: "model"}}
	if got := setMatchEntrySiblingKey("agent.mixtures.presets.fast.provider", fields[0], fields); got != "provider" {
		t.Fatalf("setMatchEntrySiblingKey = %q, want provider", got)
	}
	// Structured entry with duration & resolved override.
	durField := &configv1.Setting{Key: "timeout", Kind: configv1.Kind_KIND_DURATION}
	m, err := setEntryMapWithEdits(nil, []*configv1.Setting{durField}, map[string]string{"timeout": "1m30s"}, nil)
	if err != nil {
		t.Fatalf("duration entry: %v", err)
	}
	if m["timeout"] != int64(90) {
		t.Fatalf("duration entry timeout = %#v, want 90", m["timeout"])
	}
	// Group prefix lookup.
	if got := setFieldGroupPrefix("tls.cert", map[string]string{"tls": "TLS"}); got != "tls" {
		t.Fatalf("setFieldGroupPrefix = %q, want tls", got)
	}
}

func TestSettingsVoiceFieldValue(t *testing.T) {
	t.Parallel()
	if _, err := voiceFieldValue(&configv1.Setting{Kind: configv1.Kind_KIND_NUMBER}, "not-a-num"); err == nil {
		t.Fatal("expected error for invalid number")
	}
	got, err := voiceFieldValue(&configv1.Setting{Kind: configv1.Kind_KIND_DURATION}, "45s")
	if err != nil || strings.TrimSpace(got) != "45" {
		t.Fatalf("duration 45s -> %q, %v", got, err)
	}
	if ph := setVoiceFieldPlaceholder(&configv1.Setting{Kind: configv1.Kind_KIND_DURATION, DefaultValue: "300", Shown: "5 minutes"}); ph != "5m" {
		t.Fatalf("setVoiceFieldPlaceholder(300) = %q, want 5m", ph)
	}
	if ph := setVoiceFieldPlaceholder(&configv1.Setting{Kind: configv1.Kind_KIND_DURATION, Shown: "5 minutes"}); ph != "5m" {
		t.Fatalf("setVoiceFieldPlaceholder(5 minutes) = %q, want 5m", ph)
	}
}

func TestSettingsUXPolishHelpers(t *testing.T) {
	t.Parallel()
	if !setUpdateRedundantSaid("icebath v2.3.0 is available", "v2.3.0") {
		t.Fatal("expected redundant update said to be detected")
	}
	if got := setFormatStaleServerLine("server 4242 of profile work runs v2.2.0 instead of v2.3.0"); got != "PID 4242 (@work) — running v2.2.0 instead of v2.3.0" {
		t.Fatalf("setFormatStaleServerLine = %q", got)
	}
	if got := setServiceDoneNotice("remove"); got != "Service removed" {
		t.Fatalf("setServiceDoneNotice(remove) = %q, want Service removed", got)
	}
}

func TestSettingsProfileAndUpdateHelpers(t *testing.T) {
	t.Parallel()
	msg := setCreateProfileSummary("work", &profilev1.CreateResponse{
		Profile: &profilev1.Profile{Name: "work"},
		Seeded:  []string{"config.yaml"},
		Notes:   []string{"Ready to use"},
	})
	if !strings.Contains(msg, "Created profile work") || !strings.Contains(msg, "Ready to use") {
		t.Fatalf("setCreateProfileSummary = %q", msg)
	}
	opts := setUpdateChoiceProto(updateChoice{Channel: "main", Branch: "dev", Backup: "full", SwitchBranch: true, KeepStash: true, NoRestart: true, Force: true}, true)
	if opts.GetChannel() != "main" || opts.GetBranch() != "dev" || !opts.GetSwitchBranch() || !opts.GetKeepStash() || !opts.GetYes() {
		t.Fatalf("setUpdateChoiceProto = %+v", opts)
	}
	if got := setBackupReasonLabel("pre_restore"); got != "Pre-restore" {
		t.Fatalf("setBackupReasonLabel = %q", got)
	}
	if got := setBackupReasonLabel("hand"); got != "Manual" {
		t.Fatalf("setBackupReasonLabel(hand) = %q", got)
	}
	if got := setBackupSignerTag("own"); got != "Signed" {
		t.Fatalf("setBackupSignerTag(own) = %q", got)
	}
	if got := setBackupSignerTag("trusted"); got != "Trusted" {
		t.Fatalf("setBackupSignerTag(trusted) = %q", got)
	}
}

func isolateSettingsTestEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("ICEBATH_HOME", filepath.Join(dir, ".icebath"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, ".local", "share"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, ".local", "state"))
	t.Setenv("GIT_CEILING_DIRECTORIES", dir)
	t.Setenv("BROWSER", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("NO_PROXY", "")
	return dir
}

func TestSettingsPanelsIsolated(t *testing.T) {
	dir := isolateSettingsTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, filepath.Join(dir, "server"), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	opts := &utility.Options{Options: app.Options{
		Size:  style.Size{W: 120, H: 120},
		Theme: theme.Dark,
		Capabilities: &app.Capabilities{
			ColorProfile: app.ProfileTrueColor,
			MouseSGR:     true,
			UnicodeCore:  true,
		},
	}}

	// 1. EnvironmentPanel: ConfigService.Value lookup works end-to-end.
	hEnv := utility.Render(t, EnvironmentPanel(EnvironmentPanelProps{Runtime: runtime}), opts)
	hEnv.WaitFor(func() bool { return len(hEnv.Find(utility.Query{ID: "env-lookup-key"})) > 0 }, 15*time.Second)
	hEnv.Click(hEnv.Get(utility.Query{ID: "env-lookup-key"}))
	hEnv.Type("language.use")
	hEnv.Click(hEnv.Get(utility.Query{ID: "env-lookup-btn"}))
	hEnv.WaitFor(func() bool {
		return len(hEnv.Find(utility.Query{Text: "language.use"})) > 0 && len(hEnv.Find(utility.Query{Text: "default"})) > 0
	}, 15*time.Second)

	// 2. ProgramsPanel: PackageService.Resolve lookup works end-to-end & SplitButton has no duplicate "Check all".
	hProg := utility.Render(t, ProgramsPanel(ProgramsPanelProps{Runtime: runtime}), opts)
	hProg.WaitFor(func() bool { return len(hProg.Find(utility.Query{ID: "prog-check-all-more"})) > 0 }, 15*time.Second)
	hProg.Click(hProg.Get(utility.Query{ID: "prog-check-all-more"}))
	hProg.WaitFor(func() bool { return len(hProg.Find(utility.Query{Text: "Find command"})) > 0 }, 5*time.Second)
	if len(hProg.Find(utility.Query{Text: "Check all"})) > 1 {
		t.Fatal("Programs SplitButton dropdown contains duplicate Check all entry")
	}
	hProg.Click(hProg.Find(utility.Query{Text: "Find command"})[0])
	hProg.WaitFor(func() bool { return len(hProg.Find(utility.Query{ID: "prog-resolve-input"})) > 0 }, 5*time.Second)
	hProg.Click(hProg.Get(utility.Query{ID: "prog-resolve-input"}))
	hProg.Type("sh")
	hProg.Click(hProg.Get(utility.Query{ID: "prog-resolve-btn"}))
	hProg.WaitFor(func() bool { return len(hProg.Find(utility.Query{Text: "Search order"})) > 0 }, 10*time.Second)

	// 3. SetupPanel: Skip asks confirmation & uses plain-English "Setup preset" with Minimal mode.
	hSetup := utility.Render(t, SetupPanel(SetupPanelProps{Runtime: runtime}), opts)
	hSetup.WaitFor(func() bool {
		return len(hSetup.Find(utility.Query{ID: "setup-skip"})) > 0 && len(hSetup.Find(utility.Query{Text: "Setup preset"})) > 0
	}, 15*time.Second)
	hSetup.Click(hSetup.Get(utility.Query{ID: "setup-skip"}))
	hSetup.WaitFor(func() bool { return len(hSetup.Find(utility.Query{ID: "setup-skip-confirm-cancel"})) > 0 }, 5*time.Second)
	hSetup.Click(hSetup.Get(utility.Query{ID: "setup-skip-confirm-cancel"}))
	hSetup.WaitFor(func() bool { return len(hSetup.Find(utility.Query{ID: "setup-skip-confirm"})) == 0 }, 5*time.Second)
}

func TestShellPathDialogMismatchLayout(t *testing.T) {
	t.Parallel()
	report := &shellpathv1.ReportResponse{
		Here: true,
		Items: []*shellpathv1.Item{
			{
				Group:  "icebath",
				Title:  "Program",
				Value:  "/var/tmp/ib-1000/3993751/icebath",
				State:  "note",
				Key:    "program",
				Detail: "How it was installed: Manual install or go install.",
			},
			{
				Group:  "icebath",
				Title:  "On PATH",
				Value:  "/home/nick/.local/bin/icebath",
				State:  "warn",
				Key:    "other",
				Detail: "The first icebath on PATH is a different binary than this icebath, and this server runs /var/tmp/ib-1000/3993751/icebath.",
				Fix:    "Move /home/nick/.local/bin/icebath out of /home/nick/.local/bin, then set up the shell path.",
			},
			{
				Group:  "icebath",
				Title:  "Link",
				Value:  "/home/nick/.local/bin/icebath",
				State:  "warn",
				Key:    "link",
				Detail: "It is not a link but a different binary than this icebath.",
				Fix:    "Move /home/nick/.local/bin/icebath out of /home/nick/.local/bin, then set up the shell path.",
			},
		},
	}
	h := utility.Render(t, ShellPathDialog(ShellPathDialogProps{
		Report:  report,
		OnClose: func() {},
		Reload:  func() {},
	}), &utility.Options{Options: app.Options{
		Size:  style.Size{W: 110, H: 36},
		Theme: theme.Dark,
	}})
	h.Advance(50 * time.Millisecond)
	scr := h.Screen().String()
	for _, want := range []string{
		"PATH resolves to a different binary than this icebath.",
		"On PATH: /home/nick/.local/bin/icebath",
		"This icebath: /var/tmp/ib-1000/3993751/icebath",
		"A separate file exists here instead of a symlink to this icebath.",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("ShellPathDialog missing %q:\n%s", want, scr)
		}
	}
	if strings.Contains(scr, "program other than icebath") {
		t.Fatalf("ShellPathDialog still renders nonsensical 'program other than icebath':\n%s", scr)
	}
}
