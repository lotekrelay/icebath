package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// qaProfiles boots an isolated server and home folder and opens one Settings page through the palette.
type qaProfiles struct {
	t       *testing.T
	h       *utility.Harness
	runtime *rt.Runtime
	dir     string
	home    string
}

func newQAProfiles(t *testing.T, page string, seed func(home string)) *qaProfiles {
	t.Helper()
	dir := os.Getenv("ICEBATH_QA_DIR")
	if dir == "" {
		dir = filepath.Join(t.TempDir(), "qa")
	}
	// Shell aliases and import sources live in the home folder, so the test gets its own.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("OPENCLAW_STATE_DIR", "")
	if seed != nil {
		seed(home)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	t.Cleanup(runtime.Close)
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
	q := &qaProfiles{t: t, h: h, runtime: runtime, dir: dir, home: home}
	h.Advance(250 * time.Millisecond)
	clickID(t, h, "hdr-search")
	h.Type(page)
	h.Press("enter")
	h.Advance(100 * time.Millisecond)
	return q
}

func (q *qaProfiles) has(id string) bool { return len(q.h.Find(utility.Query{ID: id})) > 0 }

func (q *qaProfiles) text(s string) bool { return len(q.h.Find(utility.Query{Text: s})) > 0 }

func (q *qaProfiles) wait(what string, ok func() bool) {
	q.t.Helper()
	for deadline := time.Now().Add(25 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			savePNG(q.t, q.h, q.dir, "failed_"+q.t.Name()+".png")
			q.h.Press("esc")
			q.h.Advance(100 * time.Millisecond)
			clickID(q.t, q.h, "hdr-notifications")
			savePNG(q.t, q.h, q.dir, "failed_"+q.t.Name()+"_notices.png")
			q.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
		q.h.Advance(30 * time.Millisecond)
	}
	q.h.Advance(80 * time.Millisecond)
}

func (q *qaProfiles) click(id string) {
	q.t.Helper()
	q.wait(id, func() bool { return q.has(id) })
	q.h.Act(func() { q.h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center) })
	q.h.Advance(500 * time.Millisecond)
	clickID(q.t, q.h, id)
}

func (q *qaProfiles) fill(id, text string) {
	q.t.Helper()
	q.click(id)
	q.h.Press("ctrl+end")
	for range 20 {
		q.h.Press("ctrl+u")
		q.h.Press("backspace")
	}
	q.h.Type(text)
	q.h.Advance(50 * time.Millisecond)
}

func (q *qaProfiles) shot(name string) {
	q.t.Helper()
	q.h.Advance(120 * time.Millisecond)
	savePNG(q.t, q.h, q.dir, name)
}

// compact captures the page at 80x24, then any extra action there, and resizes back without remounting dialogs.
func (q *qaProfiles) compact(name string, open func()) {
	q.t.Helper()
	q.h.Resize(style.Size{W: 80, H: 24})
	q.h.Advance(200 * time.Millisecond)
	if open != nil {
		open()
	}
	q.shot(name)
	q.h.Resize(style.Size{W: 144, H: 44})
	q.h.Advance(100 * time.Millisecond)
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestQAProfiles creates, edits, renames, and deletes a profile and installs a distribution.
func TestQAProfiles(t *testing.T) {
	q := newQAProfiles(t, "Profiles", func(home string) {
		writeFiles(t, home, map[string]string{
			"dist/distribution.yaml": "name: reviewer\nversion: 1.2.0\ndescription: Code review profile\nauthor: QA\n" +
				"env_requires:\n  - name: REVIEW_TOKEN\n    description: Token for the review service\n",
			"dist/SOUL.md": "You review code.\n",
		})
	})
	ctx := context.Background()
	svc := q.runtime.Services().Profiles
	show := func(name string) *profilev1.Profile {
		resp, err := svc.Show(ctx, &profilev1.ShowRequest{Name: name})
		if err != nil {
			t.Fatalf("Show %s: %v", name, err)
		}
		return resp.GetProfile()
	}

	q.fill("prof-new-input", "research")
	q.click("prof-create-btn")
	q.wait("new profile", func() bool { return q.has("prof-detail-research") })
	q.shot("profiles_01_list_dark.png")

	q.click("prof-detail-research")
	q.wait("profile details", func() bool { return q.has("prof-name-input") })
	q.shot("profiles_02_general_dark.png")
	// Resizing across the 104-col breakpoint keeps the open dialog mounted without losing state.
	q.compact("profiles_02_general_80x24.png", func() {
		q.wait("profile details in compact", func() bool { return q.has("prof-name-input") })
	})
	q.wait("profile details after resize", func() bool { return q.has("prof-name-input") })

	q.click("prof-startup")
	q.wait("startup profile", func() bool { return q.text("Start profile: research") })
	q.click("prof-bundled")
	q.wait("bundled skills off", func() bool { return !show("research").GetBundled() })
	q.wait("bundled note", func() bool { return q.text("Bundled skills is now Off") })
	q.click("prof-sync")
	q.wait("sync refusal", func() bool { return q.text("no agent imports") })
	q.shot("profiles_03_sync_refused_dark.png")

	q.click("prof-tab-description")
	q.fill("prof-desc-input", "Finds and summarizes papers")
	q.click("prof-desc-save")
	q.wait("saved description", func() bool { return q.text("Description saved") })
	if got := show("research").GetDescription(); got != "Finds and summarizes papers" {
		t.Fatalf("description = %q", got)
	}
	q.shot("profiles_04_description_dark.png")
	// Without a configured model, Generate is cleanly disabled rather than throwing an error.
	if !q.h.Get(utility.Query{ID: "prof-desc-generate"}).State().Has(style.Disabled) {
		t.Fatal("prof-desc-generate must be disabled when no model is configured")
	}
	q.wait("clear button", func() bool { return q.has("prof-desc-clear") })
	q.click("prof-desc-clear")
	q.wait("cleared description", func() bool { return q.text("Description cleared") && show("research").GetDescription() == "" })

	q.click("prof-tab-persona")
	q.fill("prof-persona-input", "You are a careful researcher.")
	q.click("prof-persona-save")
	q.wait("saved persona", func() bool { return q.text("Persona saved") })
	persona, err := svc.Persona(ctx, &profilev1.PersonaRequest{Name: "research"})
	if err != nil || strings.TrimSpace(persona.GetText()) != "You are a careful researcher." {
		t.Fatalf("persona = %q, %v", persona.GetText(), err)
	}
	q.shot("profiles_06_persona_dark.png")

	q.click("prof-tab-aliases")
	q.fill("prof-alias-input", "icelab")
	q.click("prof-alias-add")
	// An alias starts the installed icebath program, so the server refuses one on a computer without it.
	refused := func() bool { return q.text("no icebath program was found") }
	q.wait("alias", func() bool { return q.has("prof-alias-rm-icelab") || refused() })
	q.shot("profiles_07_aliases_dark.png")
	if !refused() {
		q.click("prof-alias-rm-icelab")
		q.wait("alias removed", func() bool { return !q.has("prof-alias-rm-icelab") })
	}

	q.click("prof-tab-general")
	q.fill("prof-name-input", "papers")
	q.click("prof-rename")
	q.wait("renamed row", func() bool { return q.has("prof-detail-papers") && !q.has("prof-detail-research") })
	q.wait("renamed dialog", func() bool { return q.has("prof-name-input") })
	q.shot("profiles_08_renamed_dark.png")
	q.h.Advance(9 * time.Second) // let any rename warning toast expire before clicking modal footer
	q.click("prof-dialog-done")
	q.wait("profile dialog closed", func() bool { return !q.has("prof-dialog") })

	// Rename and delete the active profile too: this client has to follow.
	q.click("prof-use-papers")
	q.wait("switch", func() bool { return q.runtime.ShellStore.Get().Profile == "papers" })
	q.click("prof-detail-papers")
	q.fill("prof-name-input", "library")
	q.click("prof-rename")
	q.wait("client follows rename", func() bool { return q.runtime.ShellStore.Get().Profile == "library" && q.has("prof-detail-library") })
	q.wait("dialog of renamed profile", func() bool { return q.has("prof-delete") && q.has("prof-name-input") })
	q.click("prof-delete")
	q.wait("delete confirm", func() bool { return q.has("prof-delete-confirm-confirm") })
	q.shot("profiles_09_delete_confirm_dark.png")
	// The server can write a catalog cache back into the folder after the delete, so check a file it only creates with the profile.
	soul := filepath.Join(show("library").GetPath(), "SOUL.md")
	q.click("prof-delete-confirm-confirm")
	q.wait("deleted", func() bool {
		_, err := os.Stat(soul)
		return os.IsNotExist(err) && q.runtime.ShellStore.Get().Profile == "default" && !q.has("prof-dialog")
	})

	q.click("prof-install-btn")
	q.fill("prof-inst-source", filepath.Join(q.home, "dist"))
	q.click("prof-inst-preview")
	q.wait("install plan", func() bool { return q.has("prof-inst-run") })
	q.shot("profiles_10_install_plan_dark.png")
	q.click("prof-inst-run")
	q.wait("installed profile", func() bool { return q.has("prof-detail-reviewer") && !q.has("prof-install-dialog") })
	q.click("prof-detail-reviewer")
	q.click("prof-tab-distribution")
	q.wait("manifest", func() bool { return q.has("prof-dist-update") })
	q.h.Advance(5 * time.Second) // let the install and delete toasts expire: they sit over the dialog's buttons
	q.click("prof-dist-update")
	q.wait("distribution updated", func() bool { return q.text("Updated to 1.2.0") })
	q.shot("profiles_11_distribution_dark.png")
	q.click("prof-dialog-done")
	// Auto-describe is disabled until a model is configured.
	if !q.h.Get(utility.Query{ID: "prof-describe-all"}).State().Has(style.Disabled) {
		t.Fatal("prof-describe-all must be disabled when no model is configured")
	}
	q.shot("profiles_12_describe_all_dark.png")
	q.compact("profiles_13_list_80x24.png", nil)
}

// TestQAProfilesBackups creates, verifies, restores, prunes, and removes archives and snapshots.
func TestQAProfilesBackups(t *testing.T) {
	q := newQAProfiles(t, "Backups", nil)
	ctx := context.Background()
	svc := q.runtime.Services().Backup
	archives := func() []*backupv1.Archive {
		resp, err := svc.Archives(ctx, &backupv1.ArchivesRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return resp.GetArchives()
	}
	snapshots := func() []*backupv1.Snapshot {
		resp, err := svc.Snapshots(ctx, &backupv1.SnapshotsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return resp.GetSnapshots()
	}
	pick := func(id string, downs int) {
		q.click(id + "-more")
		q.wait(id+" menu", func() bool { return q.has(id + "-list") })
		for range downs {
			q.h.Press("down")
			q.h.Advance(50 * time.Millisecond)
		}
		q.h.Press("enter")
		q.h.Advance(80 * time.Millisecond)
	}

	q.wait("snapshots card", func() bool { return q.has("snap-create") })
	q.shot("backups_01_empty_dark.png")
	q.click("backup-create")
	q.wait("archive row", func() bool { all := archives(); return len(all) == 1 && q.has("backup-dl-"+all[0].GetName()) })
	name := archives()[0].GetName()
	q.fill("snap-label", "before upgrade")
	q.click("snap-create")
	// The server may take a scheduled snapshot of its own meanwhile.
	first := ""
	q.wait("snapshot row", func() bool {
		for _, s := range snapshots() {
			if s.GetLabel() == "before upgrade" {
				first = s.GetId()
			}
		}
		return first != "" && q.has("snap-verify-"+first)
	})
	q.shot("backups_02_list_dark.png")

	// An archive made right after startup can hold a database the server had not finished creating, which Verify then reports.
	verified := func() bool {
		return q.has("backup-task-done") && (q.text("All files are intact") || q.text("Signed by this server"))
	}
	q.click("backup-verify-" + name)
	q.wait("verify result", verified)
	q.shot("backups_03_verify_dark.png")
	q.click("backup-task-done")
	q.click("snap-verify-" + first)
	q.wait("snapshot verify result", verified)
	q.click("backup-task-done")

	q.click("backup-contents")
	q.wait("contents", func() bool { return q.has("backup-contents-dialog") && !q.text("Reading backup contents...") })
	q.shot("backups_04_contents_dark.png")
	q.click("backup-contents-done")
	q.click("backup-check")
	q.wait("check result", func() bool { return q.text("All databases are intact") })
	q.shot("backups_05_check_dark.png")
	q.click("backup-task-done")

	pick("snap-verify-"+first, 0)
	q.click("backup-restore-confirm-confirm")
	q.wait("restore result", func() bool { return q.has("backup-task-done") })
	q.shot("backups_06_restore_dark.png")
	q.click("backup-task-done")

	q.click("backup-prune")
	q.click("backup-prune-confirm-confirm")
	q.wait("prune notice", func() bool { return q.text("No archives over the retention limit") })
	q.click("snap-prune")
	q.click("snap-prune-confirm-confirm")
	q.wait("snapshot prune notice", func() bool { return q.text("No snapshots over the retention limit") })
	q.h.Advance(6 * time.Second)
	q.compact("backups_07_80x24.png", func() { q.wait("snapshots", func() bool { return q.has("snap-create") }) })

	pick("snap-verify-"+first, 1)
	q.wait("remove snapshot confirm", func() bool { return q.has("snap-remove-confirm-confirm") })
	q.shot("backups_08_remove_confirm_dark.png")
	q.click("snap-remove-confirm-confirm")
	q.wait("snapshot removed", func() bool { return !q.has("snap-verify-" + first) })
	pick("backup-verify-"+name, 1)
	q.click("backup-remove-confirm-confirm")
	q.wait("archive removed", func() bool { return len(archives()) == 0 && !q.has("backup-dl-"+name) })
}

// TestQAProfilesMigrate reviews, imports, syncs, undoes, and archives a seeded OpenClaw folder.
func TestQAProfilesMigrate(t *testing.T) {
	q := newQAProfiles(t, "Migrate", func(home string) {
		writeFiles(t, home, map[string]string{
			".openclaw/openclaw.json":                     `{"agents":{"defaults":{"model":{"primary":"anthropic/claude-sonnet-4-5"}}}}`,
			".openclaw/workspace/SOUL.md":                 "You are a lab assistant.\n",
			".openclaw/workspace/MEMORY.md":               "- The lab opens at nine.\n",
			".openclaw/workspace/skills/titrate/SKILL.md": "---\nname: titrate\ndescription: Plan a titration\n---\n\nMeasure twice.\n",
		})
	})
	ctx := context.Background()
	svc := q.runtime.Services().Migrate
	imports := func() []*migratev1.Standing {
		resp, err := svc.Imports(ctx, &migratev1.ImportsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return resp.GetImports()
	}

	q.wait("sources", func() bool { return q.has("mig-review-openclaw") && q.has("mig-clean-openclaw") })
	q.shot("migrate_01_sources_dark.png")
	q.click("mig-review-openclaw")
	q.wait("plan", func() bool { return q.has("mig-plan-apply") })
	q.shot("migrate_02_plan_dark.png")
	q.compact("migrate_02_plan_80x24.png", func() {
		q.wait("plan in compact", func() bool { return q.has("mig-plan-apply") })
	})
	q.wait("plan after resize", func() bool { return q.has("mig-plan-apply") })

	resp, err := svc.Plan(ctx, &migratev1.PlanRequest{Ask: &migratev1.Ask{Source: "openclaw"}})
	if err != nil {
		t.Fatal(err)
	}
	skipped := ""
	for _, it := range resp.GetItems() {
		if it.GetComes() && it.GetKind() == "skill" {
			skipped = it.GetKey()
		}
	}
	if skipped == "" {
		t.Fatalf("no skill in the plan: %v", resp.GetItems())
	}
	q.click("mig-take-" + skipped)
	q.wait("skipped item", func() bool { return q.text("is left out") })
	q.shot("migrate_03_skipped_dark.png")
	q.click("mig-tab-options")
	q.wait("options", func() bool { return q.has("mig-keys") })
	q.shot("migrate_04_options_dark.png")
	q.click("mig-tab-items")
	q.click("mig-plan-apply")
	q.wait("import result", func() bool { return q.text("imported into default") })
	q.shot("migrate_05_result_dark.png")
	q.click("mig-plan-done")
	id := imports()[0].GetLast().GetId()
	q.wait("history row", func() bool { return q.has("mig-undo-"+id) && q.has("mig-sync-"+id) })

	writeFiles(t, q.home, map[string]string{".openclaw/workspace/SOUL.md": "You are a senior lab assistant.\n"})
	q.click("mig-sync-" + id)
	q.wait("sync", func() bool { return q.text("Synced OpenClaw") })
	id = imports()[0].GetLast().GetId()
	q.wait("history after sync", func() bool { return q.has("mig-undo-" + id) })
	q.shot("migrate_06_history_dark.png")
	q.h.Advance(6 * time.Second)
	q.compact("migrate_07_80x24.png", nil)

	q.click("mig-undo-" + id)
	q.wait("undo confirm", func() bool { return q.has("mig-undo-confirm-confirm") })
	q.shot("migrate_08_undo_confirm_dark.png")
	q.click("mig-undo-confirm-confirm")
	q.wait("undone", func() bool { return q.text("Import undone") })

	q.click("mig-clean-openclaw")
	q.wait("archive confirm", func() bool { return q.has("mig-clean-confirm-confirm") })
	q.shot("migrate_09_archive_confirm_dark.png")
	q.click("mig-clean-confirm-confirm")
	q.wait("archived folder", func() bool { return q.text("Archived folders") })
	if _, err := os.Stat(filepath.Join(q.home, ".openclaw")); !os.IsNotExist(err) {
		t.Fatalf("source folder still exists: %v", err)
	}
	q.shot("migrate_10_archived_dark.png")
}
