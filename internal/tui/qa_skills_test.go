package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func writeSkillFixture(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestQASkills(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	// The Hub tab and repositories read public registries.
	network := os.Getenv("ICEBATH_QA_NETWORK") == "1"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	dir := t.TempDir()
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	skills := runtime.Services().Skills

	list := func() *skillsv1.ListResponse {
		t.Helper()
		resp, err := skills.List(ctx, &skillsv1.ListRequest{Scope: &skillsv1.Scope{Directory: runtime.CWD()}})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		return resp
	}
	find := func(name string) *skillsv1.Skill {
		for _, s := range list().GetSkills() {
			if s.GetName() == name {
				return s
			}
		}
		return nil
	}

	// Fixtures: a local skill, a modified built-in skill, a queued write, a skill folder to install and a project to trust.
	first := list()
	skillsDir := first.GetSkillsDir()
	var builtin *skillsv1.Skill
	for _, s := range first.GetSkills() {
		if s.GetSource() == "builtin" && !s.GetEssential() {
			builtin = s
			break
		}
	}
	if builtin == nil {
		t.Fatal("no built-in skill to modify")
	}
	text, err := os.ReadFile(builtin.GetPath())
	if err != nil {
		t.Fatalf("read built-in skill: %v", err)
	}
	writeSkillFixture(t, builtin.GetPath(), string(text)+"\nAlways check the result twice.\n")
	const local = "---\nname: release-notes\ndescription: Write release notes from merged pull requests.\n---\n\n# Release notes\n\n1. List the merged pull requests.\n2. Group them by area.\n"
	writeSkillFixture(t, filepath.Join(skillsDir, "release-notes", "SKILL.md"), local)
	for _, id := range []string{"ab12cd34", "ab12cd35"} {
		writeSkillFixture(t, filepath.Join(filepath.Dir(skillsDir), "pending", "skills", id+".json"),
			`{"id":"`+id+`","subsystem":"skills","action":"patch","summary":"Patch release-notes: group by label","origin":"background_review","created_at":1798700000,"payload":{"action":"patch","name":"release-notes","old_string":"Group them by area.","new_string":"Group them by label."},"reason":"Made by a background review while unattended.","target":"release-notes"}`)
	}
	folder := filepath.Join(t.TempDir(), "commit-style")
	writeSkillFixture(t, filepath.Join(folder, "SKILL.md"), "---\nname: commit-style\ndescription: Write short imperative commit subjects.\n---\n\n# Commit style\n\nUse the imperative mood.\n")
	project := filepath.Join(t.TempDir(), "demo-project")
	writeSkillFixture(t, filepath.Join(project, ".git", "HEAD"), "ref: refs/heads/main\n")

	h := utility.Render(t, tui.Root(runtime), &utility.Options{Options: app.Options{
		Size:  style.Size{W: 144, H: 44},
		Theme: theme.Dark,
		Capabilities: &app.Capabilities{
			ColorProfile: app.ProfileTrueColor,
			MouseSGR:     true,
			UnicodeCore:  true,
		},
	}})
	h.Advance(250 * time.Millisecond)

	screen := func() string { return h.Screen().String() }
	wait := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				savePNG(t, h, qaDir, "skills_failed.png")
				t.Fatalf("timed out waiting for %s\n%s", what, screen())
			}
			time.Sleep(30 * time.Millisecond)
			h.Advance(30 * time.Millisecond)
		}
		h.Advance(150 * time.Millisecond)
	}
	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	waitID := func(id string) { t.Helper(); wait("#"+id, func() bool { return has(id) }) }
	waitText := func(s string) { t.Helper(); wait(s, func() bool { return strings.Contains(screen(), s) }) }
	waitGone := func(id string) { t.Helper(); wait("#"+id+" to close", func() bool { return !has(id) }) }
	// Toasts cover the lower right corner, so let them expire before a click.
	click := func(id string) {
		t.Helper()
		waitID(id)
		h.Advance(6 * time.Second)
		if el := h.Find(utility.Query{ID: id}); len(el) > 0 {
			h.Act(func() { el[0].ScrollIntoView(style.Center) })
			h.Advance(60 * time.Millisecond)
		}
		clickID(t, h, id)
	}
	typeIn := func(id, s string) {
		t.Helper()
		click(id)
		h.Press("ctrl+a")
		h.Type(s)
		h.Advance(60 * time.Millisecond)
	}
	shot := func(name string) {
		h.Advance(300 * time.Millisecond)
		savePNG(t, h, qaDir, "skills_"+name+".png")
	}
	filter := func(s string) { typeIn("cap-skills-filter", s) }

	clickID(t, h, "hdr-search")
	h.Type("Skills")
	h.Press("enter")
	waitID("skill-review-ab12cd34")
	shot("01_installed")

	// Pending changes: edit and approve one, reject the other.
	click("skill-review-ab12cd34")
	waitText("Group them by label.")
	shot("02_review")
	click("skill-review-edit")
	waitID("skill-review-editor")
	shot("03_review_edit")
	click("skill-review-editor")
	h.Press("ctrl+a")
	h.Paste(`{"action":"patch","name":"release-notes","old_string":"Group them by area.","new_string":"Group them by team."}`)
	click("skill-review-save")
	waitText("Group them by team.")
	click("skill-review-approve")
	waitGone("skill-review-dialog")
	if got, _ := os.ReadFile(filepath.Join(skillsDir, "release-notes", "SKILL.md")); !strings.Contains(string(got), "by team") {
		t.Fatalf("approved change was not written: %s", got)
	}
	waitGone("skill-review-ab12cd34")
	click("skill-review-ab12cd35")
	click("skill-review-reject")
	waitGone("skill-review-ab12cd35")

	// Skill details, publishing form and a modified built-in skill.
	filter("release-notes")
	click("skill-show-release-notes")
	waitText("List the merged pull requests")
	shot("04_details_local")
	click("skill-publish")
	waitID("skill-publish-target")
	shot("05_publish")
	click("skill-publish-close")
	filter(builtin.GetName())
	click("skill-show-" + builtin.GetName())
	click("skill-diff")
	waitText("Always check the result twice.")
	shot("06_changes")
	click("skill-restore")
	waitID("skill-restore-confirm")
	shot("07_restore_confirm")
	click("skill-restore-confirm-confirm")
	waitGone("skill-diff")
	if find(builtin.GetName()).GetModified() {
		t.Fatal("restored skill is still modified")
	}
	click("skill-dialog-close")

	// Install from a folder of the server, discard once, then install.
	click("skills-install")
	typeIn("skill-install-id", folder)
	shot("08_install")
	click("skill-install-start")
	waitID("skill-install-commit")
	shot("09_install_scan")
	click("skill-install-discard")
	waitGone("skill-install-dialog")
	if find("commit-style") != nil {
		t.Fatal("discarded skill was installed")
	}
	click("skills-install")
	typeIn("skill-install-id", folder)
	click("skill-install-start")
	click("skill-install-commit")
	click("skill-install-done")
	if find("commit-style").GetSource() != "hub" {
		t.Fatal("skill was not installed")
	}
	filter("commit-style")
	click("skill-show-commit-style")
	click("skill-audit")
	click("skill-task-start")
	wait("audit", func() bool {
		return !has("skill-task-stop") && has("skill-task-close") && strings.Contains(screen(), "commit-style")
	})
	shot("10_audit")
	click("skill-task-close")
	click("skill-show-commit-style")
	click("skill-update")
	click("skill-task-start")
	wait("update", func() bool { return has("skill-task-start") })
	shot("11_update")
	click("skill-task-close")
	click("skills-check")
	time.Sleep(time.Second)
	h.Advance(200 * time.Millisecond)
	shot("12_checked")
	click("skills-check-more")
	waitText("Rescan folders")
	shot("13_menu")
	h.Press("down")
	h.Press("down")
	h.Press("enter")
	waitText("skill commands")

	// Bundles: create, rename, delete.
	click("skills-tab-bundles")
	click("skills-bundle-new")
	typeIn("skill-bundle-name", "ship it")
	typeIn("skill-bundle-about", "Prepare a release")
	click("skill-bundle-skills")
	h.Press("down")
	h.Press("space")
	waitText("2 selected")
	shot("14_bundle_form")
	click("skill-bundle-save")
	click("skills-bundle-edit-ship-it")
	typeIn("skill-bundle-name", "ship now")
	click("skill-bundle-save")
	waitID("skills-bundle-edit-ship-now")
	waitGone("skills-bundle-edit-ship-it")
	shot("15_bundles")
	click("skills-bundle-rm-ship-now")
	click("skills-bundle-rm-confirm-confirm")
	waitText("No skill bundles")

	// Sources: project trust, repair, built-in skills, export and import.
	click("skills-tab-sources")
	typeIn("skills-trust-path", project)
	click("skills-trust-add")
	waitID("skills-untrust-0")
	shot("16_sources")
	click("skills-untrust-0")
	waitGone("skills-untrust-0")
	click("skills-repair")
	waitText("No official skills to repair")
	typeIn("skills-official-name", "adversarial-ux-test")
	click("skills-restore")
	click("skills-restore-confirm-confirm")
	waitText("Restored adversarial-ux-test")
	click("skills-builtin-toggle")
	click("skill-optout-remove")
	shot("17_optout")
	click("skill-optout-remove")
	click("skill-optout-confirm")
	wait("opt out", func() bool { return list().GetOptedOut() })
	time.Sleep(3 * time.Second)
	h.Advance(100 * time.Millisecond)
	click("skills-builtin-toggle")
	wait("opt in", func() bool { return !list().GetOptedOut() })

	snapshot := filepath.Join(t.TempDir(), "skills.json")
	click("skills-export")
	typeIn("skill-transfer-path", snapshot)
	click("skill-transfer-start")
	waitText("Exported 2 skills")
	shot("18_export")
	click("skill-transfer-done")
	if _, err := os.Stat(snapshot); err != nil {
		t.Fatalf("export: %v", err)
	}
	click("skills-tab-installed")
	filter("adversarial-ux-test")
	click("skill-show-adversarial-ux-test")
	click("skill-uninstall")
	click("skill-uninstall-confirm-confirm")
	waitGone("skill-dialog")
	if find("adversarial-ux-test") != nil {
		t.Fatal("skill was not uninstalled")
	}
	click("skills-tab-sources")
	click("skills-import")
	typeIn("skill-transfer-path", snapshot)
	shot("19_import")
	click("skill-transfer-start")
	waitID("skill-transfer-done")
	shot("20_import_result")
	click("skill-transfer-install-0")
	waitText("Installed adversarial-ux-test")
	if find("adversarial-ux-test") == nil {
		t.Fatal("imported skill was not installed")
	}
	click("skill-transfer-done")

	if network {
		// Hub: browse, search and preview.
		click("skills-tab-hub")
		wait("hub", func() bool { return !strings.Contains(screen(), "Loading registry skills") })
		shot("21_hub")
		typeIn("skills-hub-query", "git")
		h.Press("enter")
		h.Advance(100 * time.Millisecond)
		wait("hub search", func() bool { return !strings.Contains(screen(), "Loading registry skills") })
		shot("22_hub_search")

		click("skills-hub-search")
		typeIn("skills-hub-query", "1password")
		h.Press("enter")
		hits, err := skills.Search(ctx, &skillsv1.SearchRequest{Query: "1password", Source: "official", Limit: 1})
		if err != nil || len(hits.GetSkills()) == 0 {
			t.Fatalf("Search: %v", err)
		}
		official := "official:" + hits.GetSkills()[0].GetIdentifier()
		click("skills-hub-show-" + official)
		wait("preview", func() bool { return !strings.Contains(screen(), "Loading preview...") })
		shot("23_hub_details")
		click("skill-hub-install")
		click("skill-install-commit")
		click("skill-install-done")
		waitText("Installed")
		if find("1password").GetSource() != "hub" {
			t.Fatal("official skill was not installed")
		}
		shot("24_hub_installed")
	}

	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(200 * time.Millisecond)
	tabs := []string{"installed", "bundles", "sources"}
	if network {
		tabs = append(tabs, "hub")
	}
	for _, tab := range tabs {
		click("skills-tab-" + tab)
		time.Sleep(300 * time.Millisecond)
		h.Advance(400 * time.Millisecond)
		shot("30_" + tab + "_80x24")
	}
	click("skills-tab-installed")
	filter("release-notes")
	click("skill-show-release-notes")
	waitText("Location")
	shot("31_details_80x24")
	click("skill-dialog-close")

	if !network {
		return
	}
	click("skills-tab-sources")
	typeIn("skills-tap-repo", "anthropics/skills")
	click("skills-tap-add")
	waitID("skills-tap-rm-anthropics/skills")
	shot("32_tap_80x24")
	click("skills-tap-rm-anthropics/skills")
	click("skills-tap-rm-confirm-confirm")
	waitGone("skills-tap-rm-anthropics/skills")
}
