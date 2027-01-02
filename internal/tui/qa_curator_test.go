package tui_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	curatorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1"
	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

type curatorQA struct {
	t   *testing.T
	h   *utility.Harness
	dir string
}

func (q curatorQA) has(id string) bool     { return len(q.h.Find(utility.Query{ID: id})) > 0 }
func (q curatorQA) shows(text string) bool { return len(q.h.Find(utility.Query{Text: text})) > 0 }

func (q curatorQA) wait(what string, cond func() bool) {
	q.t.Helper()
	q.h.WaitFor(cond, 10*time.Second)
	if !cond() {
		savePNG(q.t, q.h, q.dir, "curator_failure.png")
		q.t.Fatalf("timed out waiting for %s", what)
	}
	q.h.Advance(80 * time.Millisecond)
}

func (q curatorQA) click(id string) {
	q.t.Helper()
	q.wait(id, func() bool { return q.has(id) })
	q.h.Advance(5 * time.Second) // let toasts expire so they do not cover the control
	clickID(q.t, q.h, id)
}

func (q curatorQA) fill(id, text string) {
	q.t.Helper()
	q.click(id)
	q.h.Press("end")
	q.h.Press("ctrl+u")
	q.h.Type(text)
	q.h.Advance(60 * time.Millisecond)
}

func (q curatorQA) confirm(id string) {
	q.t.Helper()
	q.click(id + "-confirm")
	q.wait(id+" to close", func() bool { return !q.has(id) })
}

func (q curatorQA) shot(name string) {
	q.t.Helper()
	q.h.Advance(5 * time.Second) // let toasts expire
	savePNG(q.t, q.h, q.dir, name)
}

func startCuratorQA(t *testing.T) (curatorQA, *rt.Runtime, context.Context) {
	t.Helper()
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	t.Cleanup(func() { runtime.Close() })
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
	return curatorQA{t: t, h: h, dir: qaDir}, runtime, ctx
}

func (q curatorQA) open(title, id string) {
	q.t.Helper()
	q.click("hdr-search")
	q.h.Type(title)
	q.h.Press("enter")
	q.wait(title, func() bool { return q.has(id) })
}

func TestQACuratorSkills(t *testing.T) {
	q, runtime, ctx := startCuratorQA(t)
	svcs := runtime.Services()

	mem, err := svcs.Memory.State(ctx, &memoryv1.StateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	skills := filepath.Join(filepath.Dir(filepath.Dir(mem.GetTargets()[0].GetPath())), "skills")
	for _, name := range []string{"qa-alpha", "qa-beta"} {
		if err := os.MkdirAll(filepath.Join(skills, name), 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + name + "\ndescription: Checks release notes for " + name + "\n---\n\n# " + name + "\n\nRead the changelog.\n"
		if err := os.WriteFile(filepath.Join(skills, name, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	skill := func(name string) *curatorv1.Skill {
		st, err := svcs.Curator.State(ctx, &curatorv1.StateRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, sk := range st.GetSkills() {
			if sk.GetName() == name {
				return sk
			}
		}
		return nil
	}

	q.wait("server to list the new skills", func() bool { return skill("qa-alpha") != nil && skill("qa-beta") != nil })
	q.open("Skills", "skills-tabs-curator")
	q.click("skills-tabs-curator")
	q.wait("curator tabs", func() bool { return q.has("cur-tab-skills") })
	q.shot("curator_01_runs_dark.png")
	q.click("cur-tab-skills")
	q.fill("cur-skills-filter", "qa-")
	q.wait("filtered skills", func() bool { return q.has("cur-manage-qa-alpha") && q.has("cur-manage-qa-beta") })
	q.shot("curator_02_skills_dark.png")

	q.click("cur-manage-qa-alpha")
	q.click("cur-pin")
	q.wait("pin", func() bool { return skill("qa-alpha").GetPinned() && q.shows("· pinned") })
	q.click("cur-lock")
	q.wait("lock", func() bool { return skill("qa-alpha").GetLocked() && q.shows("· locked") })
	q.shot("curator_03_manage_dark.png")
	q.click("cur-lock")
	q.wait("unlock", func() bool { return !skill("qa-alpha").GetLocked() && !q.shows("· locked") })
	q.click("cur-pin")
	q.wait("unpin", func() bool { return !skill("qa-alpha").GetPinned() && !q.shows("· pinned") })
	q.click("cur-adopt")
	q.wait("adopt", func() bool { return skill("qa-alpha").GetTended() && !q.has("cur-adopt") })
	q.click("cur-manage-done")
	q.wait("dialog to close", func() bool { return !q.has("cur-manage-dialog") })

	// Archive and restore qa-beta.
	q.fill("cur-skills-filter", "qa-beta")
	q.click("cur-manage-qa-beta")
	q.click("cur-archive")
	q.click("cur-restore-qa-beta")
	q.wait("restore", func() bool { return q.has("cur-manage-qa-beta") })

	// Snapshots: take one, change a skill, compare, restore the skill, remove the snapshot.
	q.click("cur-tab-snapshots")
	q.fill("cur-snap-reason", "Before cleanup")
	q.click("cur-snap-take")
	q.wait("snapshot", func() bool { return q.shows("Before cleanup") })
	snaps, err := svcs.Curator.Snapshots(ctx, &curatorv1.SnapshotsRequest{})
	if err != nil || len(snaps.GetSnapshots()) == 0 {
		t.Fatalf("snapshots: %v %v", snaps, err)
	}
	sid := snaps.GetSnapshots()[0].GetId()
	alpha := filepath.Join(skills, "qa-alpha", "SKILL.md")
	orig, _ := os.ReadFile(alpha)
	if err := os.WriteFile(alpha, []byte(strings.Replace(string(orig), "Read the changelog.", "Read the changelog and the tags.", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	q.shot("curator_04_snapshots_dark.png")
	q.click("cur-snap-diff-" + sid)
	q.click("cur-diff-file-0")
	q.wait("diff", func() bool { return q.has("cur-diff-view") })
	q.shot("curator_05_diff_dark.png")
	q.click("cur-snap-skill-qa-alpha")
	q.wait("restore confirm", func() bool { return q.has("cur-snap-restore-confirm") })
	q.shot("curator_06_restore_confirm_dark.png")
	q.confirm("cur-snap-restore-confirm")
	q.wait("skill restored from snapshot", func() bool {
		b, _ := os.ReadFile(alpha)
		return string(b) == string(orig)
	})
	q.wait("restore result", func() bool { return q.shows("Restored") })
	q.click("cur-snap-restore-" + sid)
	q.wait("restore confirm", func() bool { return q.has("cur-snap-restore-confirm") && !q.shows("Restored") })
	q.confirm("cur-snap-restore-confirm")
	q.wait("restore result", func() bool { return q.shows("Restored") })
	q.click("cur-snap-rm-" + sid)
	q.confirm("cur-snap-rm-confirm")
	q.wait("snapshot removed", func() bool { return !q.has("cur-snap-rm-" + sid) })

	// Prune archives the managed skill once it looks unused; Purge deletes it once the archive copy is old.
	usage := filepath.Join(skills, ".usage.json")
	dates := regexp.MustCompile(`"20\d\d-[^"]*"`)
	q.click("cur-tab-skills")
	q.fill("cur-prune-days", "30")
	// The server may write the usage file at the same moment, so age it again when the preview finds nothing.
	for try := 0; try < 5 && !q.has("cur-sweep-confirm"); try++ {
		raw, err := os.ReadFile(usage)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(usage, dates.ReplaceAll(raw, []byte(`"2020-01-01T00:00:00Z"`)), 0o644); err != nil {
			t.Fatal(err)
		}
		q.click("cur-prune")
		q.h.WaitFor(func() bool { return q.has("cur-sweep-confirm") || q.shows("No skills have been unused") }, 5*time.Second)
	}
	q.wait("prune confirm", func() bool { return q.has("cur-sweep-confirm") && q.shows("qa-alpha") })
	q.shot("curator_07_prune_dark.png")
	q.confirm("cur-sweep-confirm")
	q.wait("pruned", func() bool { return skill("qa-alpha").GetState() == "archived" })
	old := time.Now().Add(-90 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(skills, ".archive", "qa-alpha"), old, old); err != nil {
		t.Fatal(err)
	}
	q.fill("cur-purge-days", "30")
	q.click("cur-purge")
	q.confirm("cur-sweep-confirm")
	q.wait("purged", func() bool { return skill("qa-alpha") == nil })

	// Revert the purge from the change history.
	q.click("cur-tab-changes")
	q.wait("changes", func() bool { return q.shows("purge") })
	q.shot("curator_08_changes_dark.png")
	changes, err := svcs.Curator.Changes(ctx, &curatorv1.ChangesRequest{Skill: "qa-alpha"})
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range changes.GetChanges() {
		if ch.GetAction() == "purge" {
			q.click("cur-revert-" + ch.GetId())
			break
		}
	}
	q.confirm("cur-revert-confirm")
	q.wait("reverted", func() bool { return skill("qa-alpha") != nil })

	// Changes of one skill.
	q.click("cur-tab-skills")
	q.fill("cur-skills-filter", "qa-beta")
	q.click("cur-manage-qa-beta")
	q.click("cur-skill-changes")
	q.wait("skill changes", func() bool { return q.shows("Changes to qa-beta") })

	q.h.Resize(style.Size{W: 80, H: 24})
	q.shot("curator_09_changes_80x24_dark.png")
	q.click("cur-tab-skills")
	q.shot("curator_10_skills_80x24_dark.png")
	q.click("cur-tab-snapshots")
	q.shot("curator_11_snapshots_80x24_dark.png")
}

func TestQACuratorMemory(t *testing.T) {
	q, runtime, ctx := startCuratorQA(t)
	svcs := runtime.Services()
	entries := func(target string) []string {
		st, err := svcs.Memory.State(ctx, &memoryv1.StateRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, tg := range st.GetTargets() {
			if tg.GetName() == target {
				return tg.GetEntries()
			}
		}
		return nil
	}

	q.open("Memory", "mem-add-memory")
	for i, text := range []string{"Deploys run from the release branch.", "The staging database resets every night."} {
		q.click("mem-add-memory")
		q.click("mem-editor")
		q.h.Type(text)
		if i == 0 {
			q.shot("memory_01_add_dark.png")
		}
		q.click("mem-entry-save")
		q.wait("entry saved", func() bool { return !q.has("mem-entry-dialog") && len(entries("memory")) == i+1 })
	}
	q.click("mem-exp-memory")
	q.wait("entries", func() bool { return q.has("mem-edit-memory-1") })
	q.shot("memory_02_stores_dark.png")
	q.click("mem-edit-memory-0")
	q.click("mem-editor")
	q.h.Press("ctrl+end")
	q.h.Type(" Tag first.")
	q.click("mem-entry-save")
	q.wait("edit", func() bool {
		return strings.HasSuffix(entries("memory")[0], "Tag first.") && !q.has("mem-entry-dialog")
	})
	q.click("mem-rm-memory-1")
	q.confirm("mem-rm-confirm")
	q.wait("remove", func() bool { return len(entries("memory")) == 1 })

	// Journey: open, edit and remove the note.
	q.click("mem-tab-journey")
	q.click("mem-journey-kind-memory")
	q.wait("journey note", func() bool { return q.shows("Deploys run") })
	q.shot("memory_03_journey_dark.png")
	q.click("mem-node-0")
	q.wait("node text", func() bool { return q.has("mem-node-save") })
	q.click("mem-editor")
	q.h.Press("ctrl+end")
	q.h.Type(" Then push.")
	q.shot("memory_04_node_dark.png")
	q.click("mem-node-save")
	q.wait("node edit", func() bool { return strings.HasSuffix(entries("memory")[0], "Then push.") && !q.has("mem-node-dialog") })
	q.click("mem-journey-kind-timeline")
	q.wait("timeline", func() bool { return q.shows("Notes written") })
	q.shot("memory_05_timeline_dark.png")
	q.click("mem-journey-kind-memory")
	q.click("mem-node-0")
	q.click("mem-node-rm")
	q.confirm("mem-node-rm-confirm")
	q.wait("node removed", func() bool { return len(entries("memory")) == 0 })

	// Reset one store.
	q.click("mem-tab-stores")
	q.click("mem-add-user")
	q.click("mem-editor")
	q.h.Type("Prefers short answers.")
	q.click("mem-entry-save")
	q.click("mem-reset-user")
	q.wait("reset preview", func() bool { return q.has("mem-reset-confirm") })
	q.shot("memory_06_reset_dark.png")
	q.confirm("mem-reset-confirm")
	q.wait("reset", func() bool { return len(entries("user")) == 0 })

	// Services: open a setup form. Choose one that installs nothing, then turn it off.
	q.click("mem-tab-services")
	q.shot("memory_07_services_dark.png")
	st, err := svcs.Memory.State(ctx, &memoryv1.StateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, svc := range st.GetServices() {
		if !svc.GetInstalled() {
			continue
		}
		q.click("mem-svc-" + svc.GetName())
		q.wait("service form", func() bool { return q.has("mem-service-dialog") })
		q.shot("memory_08_service_dark.png")
		// Point the service at a closed local port so the test never reaches a public site.
		for i, f := range svc.GetFields() {
			if f.GetTitle() == "Address" {
				q.fill(fmt.Sprintf("mem-svc-field-%d", i), "http://127.0.0.1:9")
			}
		}
		q.click("mem-svc-save")
		q.wait("service on", func() bool { return q.has("mem-svc-off") })
		saved, err := svcs.Memory.State(ctx, &memoryv1.StateRequest{})
		if err != nil || saved.GetService() != svc.GetName() {
			t.Fatalf("service not saved: %q %v", saved.GetService(), err)
		}
		q.click("mem-svc-off")
		q.confirm("mem-builtin-confirm")
		q.wait("service off", func() bool { return !q.has("mem-svc-off") })
		break
	}

	q.h.Resize(style.Size{W: 80, H: 24})
	q.shot("memory_09_services_80x24_dark.png")
	q.h.Act(func() { q.h.Get(utility.Query{ID: "mem-tab-stores"}).ScrollIntoView(style.Start) })
	q.click("mem-tab-stores")
	q.shot("memory_10_stores_80x24_dark.png")
	q.click("mem-tab-journey")
	q.shot("memory_11_journey_80x24_dark.png")
}

func TestQACuratorHooks(t *testing.T) {
	q, runtime, ctx := startCuratorQA(t)
	svcs := runtime.Services()
	list := func() *hooksv1.ListResponse {
		resp, err := svcs.Hooks.List(ctx, &hooksv1.ListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	q.open("Hooks", "hooks-add")
	q.click("hooks-add")
	q.fill("hook-form-command", "echo '{}'")
	if q.has("hook-form-matcher") {
		q.fill("hook-form-matcher", "web_.*")
		q.wait("match", func() bool { return q.shows("Matches ") })
	}
	q.click("hook-form-allow")
	q.shot("hooks_01_add_dark.png")
	q.click("hook-form-save")
	q.wait("hook added", func() bool { return !q.has("hook-form-dialog") && q.has("hk-edit-0") })
	if hk := list().GetHooks()[0]; !hk.GetAllowed() || hk.GetMatcher() != "web_.*" {
		t.Fatalf("hook not saved as filled: %v", hk)
	}
	q.click("hk-edit-0")
	q.fill("hook-form-timeout", "7")
	q.click("hook-form-save")
	q.wait("hook edited", func() bool { return list().GetHooks()[0].GetTimeout() == 7 && !q.has("hook-form-dialog") })
	q.click("hk-edit-0-more")
	q.wait("hook menu", func() bool { return q.shows("Test") })
	q.h.Press("home")
	q.h.Press("enter")
	q.wait("test result", func() bool { return q.shows("Exit code 0") })
	q.shot("hooks_02_test_dark.png")
	q.click("hook-result-done")
	q.click("hooks-check")
	q.wait("check result", func() bool { return q.shows("no problems") })
	q.shot("hooks_03_check_dark.png")
	q.click("hook-result-done")
	q.shot("hooks_04_shell_dark.png")

	// Hook folder.
	folder := filepath.Join(list().GetRoots()[0], "notify")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho '{}'\n"
	if err := os.WriteFile(filepath.Join(folder, "run.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	yaml := "name: Notify\ndescription: Logs each finished reply\nevents: [post_llm_call, on_session_end]\ncommand: ./run.sh\n"
	if err := os.WriteFile(filepath.Join(folder, "HOOK.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	q.click("hooks-tab-folders")
	q.click("hf-allow-0")
	q.wait("folder allow confirm", func() bool { return q.has("hf-allow-confirm-confirm") })
	q.click("hf-allow-confirm-confirm")
	q.wait("folder allowed", func() bool { return q.has("hf-rev-0") })
	q.shot("hooks_05_folders_dark.png")
	q.click("hf-test-0")
	q.wait("folder test", func() bool { return q.shows("Exit code 0") })
	q.click("hook-result-done")
	q.click("hf-on-0")
	q.wait("folder off", func() bool { return list().GetFolders()[0].GetOff() })
	q.click("hf-on-0")
	q.wait("folder on", func() bool { return !list().GetFolders()[0].GetOff() })
	q.click("hf-rev-0")
	q.wait("folder revoked", func() bool { return q.has("hf-allow-0") })

	// Webhook posting to a local listener.
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		posts.Add(1)
	}))
	defer srv.Close()
	if _, err := runtime.Client().SaveSettings(ctx, icebath.SettingsSave{
		Values:    []icebath.SettingValue{{Key: "web.allow_private_urls", Value: true}},
		Consented: true,
	}); err != nil {
		t.Fatalf("allow private URLs: %v", err)
	}
	q.click("hooks-tab-webhooks")
	q.shot("hooks_06_webhooks_empty_dark.png")
	q.click("hooks-add-webhook")
	q.fill("webhook-form-url", srv.URL)
	q.fill("webhook-form-name", "Team log")
	q.click("webhook-form-events")
	q.wait("event selected", func() bool { return q.shows("1 selected") })
	q.fill("webhook-form-secret", "s3cret-value")
	if q.shows("s3cret-value") {
		t.Fatal("the signing secret is shown in clear text")
	}
	q.shot("hooks_07_webhook_form_dark.png")
	q.click("webhook-form-save")
	q.wait("webhook added", func() bool { return q.has("wh-edit-0") && !q.has("webhook-form-dialog") })
	if wh := list().GetWebhooks()[0]; !wh.GetSigned() || wh.GetName() != "Team log" {
		t.Fatalf("webhook not saved as filled: %v", wh)
	}
	q.click("wh-test-0")
	q.wait("webhook test", func() bool { return posts.Load() > 0 && !q.shows("Sending sample event...") })
	q.shot("hooks_08_webhook_test_dark.png")
	q.click("hook-result-done")
	q.click("wh-edit-0")
	q.fill("webhook-form-name", "Audit log")
	q.click("webhook-form-save")
	q.wait("webhook edited", func() bool { return q.shows("Audit log") && !q.has("webhook-form-dialog") })
	if !list().GetWebhooks()[0].GetSigned() {
		t.Fatal("editing the name dropped the saved secret")
	}
	q.shot("hooks_09_webhooks_dark.png")

	q.h.Resize(style.Size{W: 80, H: 24})
	q.shot("hooks_10_webhooks_80x24_dark.png")
	q.click("hooks-tab-folders")
	q.shot("hooks_11_folders_80x24_dark.png")
	q.click("hooks-tab-shell")
	q.shot("hooks_12_shell_80x24_dark.png")
	q.click("hooks-add")
	q.shot("hooks_13_form_80x24_dark.png")
	q.click("hook-form-cancel")
	q.h.Resize(style.Size{W: 144, H: 44})
	q.click("hooks-tab-webhooks")
	q.click("wh-rm-0")
	q.confirm("wh-rm-confirm")
	q.wait("webhook removed", func() bool { return len(list().GetWebhooks()) == 0 && q.shows("No webhooks") })
}
