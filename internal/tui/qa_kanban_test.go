package tui_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// TestQAKanban drives the task dialog and the bulk edit of the Kanban section against a live isolated server.
func TestQAKanban(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	home := t.TempDir()
	runtime, err := rt.ConnectIsolated(ctx, home, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	kanban := runtime.Services().Kanban

	save := func(req *kanbanv1.SaveRequest, title, body string) string {
		t.Helper()
		req.Title, req.Body = &title, &body
		resp, err := kanban.Save(ctx, req)
		if err != nil {
			t.Fatalf("save %q: %v", title, err)
		}
		return resp.GetTask().GetId()
	}
	audit := save(&kanbanv1.SaveRequest{}, "Audit color contrast", "Check every surface in light and dark mode.")
	notes := save(&kanbanv1.SaveRequest{}, "Write release notes", "Cover the 2.0 changes.")
	ship := save(&kanbanv1.SaveRequest{}, "Ship the build", "Tag and publish.")
	idea := save(&kanbanv1.SaveRequest{Triage: true}, "Offline mode", "Work without a network.")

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
	h.Advance(250 * time.Millisecond)

	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	shows := func(text string) bool { return len(h.Find(utility.Query{Text: text})) > 0 }
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		h.WaitFor(cond, 10*time.Second)
		if !cond() {
			savePNG(t, h, qaDir, "kanban_failed.png")
			t.Fatalf("timed out waiting for %s", what)
		}
		h.Advance(80 * time.Millisecond)
	}
	task := func(id string) *kanbanv1.TaskResponse {
		t.Helper()
		resp, err := kanban.Task(ctx, &kanbanv1.TaskRequest{Id: id})
		if err != nil {
			t.Fatalf("task %s: %v", id, err)
		}
		return resp
	}
	click := func(id string) {
		t.Helper()
		waitFor(id, func() bool { return has(id) })
		// Let reloads from the previous step land before the layout is measured.
		time.Sleep(150 * time.Millisecond)
		h.Advance(60 * time.Millisecond)
		h.Act(func() { h.Get(utility.Query{ID: id}).ScrollIntoView(style.AlignAuto) })
		h.Advance(60 * time.Millisecond)
		clickID(t, h, id)
	}
	pick := func(id, option string) {
		t.Helper()
		before := len(h.Find(utility.Query{Text: option}))
		click(id)
		waitFor("option "+option, func() bool { return len(h.Find(utility.Query{Text: option})) > before })
		found := h.Find(utility.Query{Text: option})
		h.Click(found[len(found)-1])
		h.Advance(80 * time.Millisecond)
	}
	fill := func(id, text string) {
		t.Helper()
		click(id)
		h.Press("end")
		h.Press("ctrl+u")
		h.Type(text)
		h.Advance(60 * time.Millisecond)
	}

	click("hdr-search")
	h.Type("Tasks")
	h.Press("enter")
	waitFor("task cards", func() bool { return has("task-card-" + audit) })
	click("task-card-" + audit)
	waitFor("inspector", func() bool { return has("tk-edit") && shows("unassigned · scratch") })
	savePNG(t, h, qaDir, "kanban_01_inspector.png")
	fill("tk-comment-input", "Start with the sidebar")
	click("tk-comment-send")
	waitFor("posted comment", func() bool { return shows("Comments (1)") && shows(": Start with the sidebar") })
	savePNG(t, h, qaDir, "kanban_01b_comment.png")
	click("tk-edit-more")
	waitFor("edit menu", func() bool { return shows("Bulk edit...") })
	savePNG(t, h, qaDir, "kanban_02_edit_menu.png")
	h.Press("esc")
	h.Advance(80 * time.Millisecond)

	// Setup: Assignees, SetModel, SetWorkspace.
	click("tk-edit")
	waitFor("setup tab", func() bool { return has("tkd-assignee") })
	pick("tkd-effort", "medium")
	waitFor("saved effort", func() bool { return task(audit).GetTask().GetEffort() == "medium" })
	click("tkd-model")
	h.Type("test-model")
	h.Advance(80 * time.Millisecond)
	h.Press("enter")
	waitFor("saved model", func() bool { return task(audit).GetTask().GetModel() == "test-model" && shows("test-model") })
	pick("tkd-ws-kind", "Existing folder")
	waitFor("folder field", func() bool { return has("tkd-ws-path") && has("tkd-ws-save") })
	folder := t.TempDir()
	fill("tkd-ws-path", folder)
	savePNG(t, h, qaDir, "kanban_03_setup.png")
	click("tkd-ws-save")
	waitFor("saved workspace", func() bool { return task(audit).GetTask().GetWorkspacePath() == folder && !has("tkd-ws-save") })
	fill("tkd-priority", "3")
	waitFor("details save button", func() bool { return has("tkd-details-save") })
	click("tkd-details-save")
	waitFor("saved priority", func() bool { return task(audit).GetTask().GetPriority() == 3 && !has("tkd-details-save") })
	savePNG(t, h, qaDir, "kanban_04_setup_saved.png")

	// Links: Link and Unlink.
	click("tkd-tab-links")
	waitFor("links tab", func() bool { return has("tkd-link-task") })
	pick("tkd-link-task", "Write release notes")
	click("tkd-link-add")
	waitFor("parent link", func() bool { return has("tkd-unlink-parent-"+notes) && shows("Linked ") })
	pick("tkd-link-kind", "Blocks")
	pick("tkd-link-task", "Ship the build")
	click("tkd-link-add")
	waitFor("child link", func() bool { return has("tkd-unlink-child-"+ship) && shows("Linked ") })
	savePNG(t, h, qaDir, "kanban_05_links.png")
	click("tkd-unlink-parent-" + notes)
	waitFor("parent unlink", func() bool {
		return !has("tkd-unlink-parent-"+notes) && len(task(audit).GetParents()) == 0 && shows("Unlinked ")
	})
	click("tkd-unlink-child-" + ship)
	waitFor("child unlink", func() bool { return !has("tkd-unlink-child-"+ship) && len(task(audit).GetChildren()) == 0 })

	// Files: Attach, Download and Detach.
	local := t.TempDir()
	content := bytes.Repeat([]byte("contrast\n"), 600_000)
	if err := os.WriteFile(filepath.Join(local, "report.txt"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	click("tkd-tab-files")
	waitFor("files tab", func() bool { return has("tkd-attach-path") })
	fill("tkd-attach-path", filepath.Join(local, "missing.txt"))
	click("tkd-attach")
	waitFor("missing file error", func() bool { return shows("no such file") })
	fill("tkd-attach-path", filepath.Join(local, "report.txt"))
	click("tkd-attach")
	waitFor("attachment", func() bool { return len(task(audit).GetAttachments()) == 1 && shows("report.txt") })
	file := task(audit).GetAttachments()[0].GetId()
	waitFor("attachment row", func() bool { return has(fmt.Sprintf("tkd-save-%d", file)) })
	savePNG(t, h, qaDir, "kanban_06_files.png")
	click(fmt.Sprintf("tkd-save-%d", file))
	waitFor("download form", func() bool { return has("tkd-save-path") })
	fill("tkd-save-path", filepath.Join(local, "report.txt"))
	click("tkd-save-start")
	waitFor("existing file error", func() bool { return shows("exists") })
	savePNG(t, h, qaDir, "kanban_07_download.png")
	fill("tkd-save-path", filepath.Join(local, "copy.txt"))
	click("tkd-save-start")
	waitFor("download", func() bool { return has("tkd-attach-path") })
	if got, err := os.ReadFile(filepath.Join(local, "copy.txt")); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("downloaded file differs: %d bytes, %v", len(got), err)
	}
	click(fmt.Sprintf("tkd-detach-%d", file))
	waitFor("detach confirm", func() bool { return has("tkd-confirm-confirm") })
	h.Press("esc")
	waitFor("detach confirm to close", func() bool { return !has("tkd-confirm-confirm") })
	if !has("tkd-dialog") {
		t.Fatalf("Esc in the confirm also closed the task dialog")
	}
	click(fmt.Sprintf("tkd-detach-%d", file))
	waitFor("detach confirm", func() bool { return has("tkd-confirm-confirm") })
	click("tkd-confirm-confirm")
	waitFor("detach", func() bool { return len(task(audit).GetAttachments()) == 0 && shows("No attachments") })

	// Worker: Claim, Heartbeat, Inspect and Terminate.
	click("tkd-tab-worker")
	waitFor("claim form", func() bool { return has("tkd-claim") })
	savePNG(t, h, qaDir, "kanban_08_claim.png")
	fill("tkd-claim-hours", "2")
	click("tkd-claim")
	waitFor("claim", func() bool { return has("tkd-beat") && shows("Claimed ") })
	if run := task(audit).GetRuns()[0]; run.GetLeaseSeconds() != 7200 {
		t.Fatalf("claim lease is %d seconds, want 7200", run.GetLeaseSeconds())
	}
	fill("tkd-beat-note", "Half done")
	click("tkd-beat")
	waitFor("heartbeat", func() bool { return shows("Heartbeat recorded") })
	savePNG(t, h, qaDir, "kanban_09_worker.png")

	// Assign on a running task asks first, then reclaims it.
	click("tkd-tab-setup")
	waitFor("setup tab", func() bool { return has("tkd-assignee") })
	pick("tkd-assignee", "default")
	waitFor("reassign confirm", func() bool { return has("tkd-confirm-confirm") })
	fill("tkd-confirm-reason", "Handing over")
	savePNG(t, h, qaDir, "kanban_10_reassign.png")
	click("tkd-confirm-confirm")
	waitFor("assignee", func() bool { return task(audit).GetTask().GetAssignee() == "default" })

	// Log and Context.
	click("tkd-tab-context")
	waitFor("context", func() bool { return shows("Worker context") })
	savePNG(t, h, qaDir, "kanban_11_context.png")
	click("tkd-tab-log")
	waitFor("log", func() bool { return shows("Worker log") || shows("No worker log yet") })
	savePNG(t, h, qaDir, "kanban_12_log.png")
	logs := filepath.Join(home, "kanban", "boards", "default", "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	lines := "first line\n" + strings.Repeat("\x1b[32mok\x1b[0m\tchecked one more surface\n", 2000) + "last line\n"
	if err := os.WriteFile(filepath.Join(logs, audit+".log"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	click("tkd-text-refresh")
	waitFor("log tail", func() bool { return has("tkd-text-full") && shows("last line") })
	savePNG(t, h, qaDir, "kanban_12_log_tail.png")
	click("tkd-text-full")
	waitFor("full log", func() bool { return !has("tkd-text-full") && shows("Worker log") })
	click("tkd-done")
	waitFor("dialog to close", func() bool { return !has("tkd-dialog") })

	// Terminate a hand claim.
	click("task-card-" + ship)
	click("tk-edit")
	click("tkd-tab-worker")
	waitFor("claim form", func() bool { return has("tkd-claim") })
	click("tkd-claim")
	waitFor("claim", func() bool { return has("tkd-terminate") && shows("Claimed ") })
	click("tkd-terminate")
	waitFor("terminate confirm", func() bool { return has("tkd-confirm-reason") })
	fill("tkd-confirm-reason", "Wrong task")
	click("tkd-confirm-confirm")
	waitFor("terminate", func() bool { return task(ship).GetTask().GetRun() == 0 && has("tkd-claim") && shows("Past attempts") })
	savePNG(t, h, qaDir, "kanban_13_terminated.png")
	click("tkd-done")

	// Plan: Estimate, Specify and Decompose. No model is configured, so each shows the server's reason.
	click("kanban-prev-cols")
	h.Advance(80 * time.Millisecond)
	for range 8 {
		if has("task-card-" + idea) {
			break
		}
		click("kanban-prev-cols")
	}
	click("task-card-" + idea)
	click("tk-edit")
	click("tkd-tab-plan")
	waitFor("plan tab", func() bool { return has("tkd-specify") && has("tkd-decompose") })
	click("tkd-estimate")
	waitFor("estimate", func() bool { return shows("no estimate") })
	click("tkd-specify")
	waitFor("specify result", func() bool { return shows("Result") && shows("failed") })
	savePNG(t, h, qaDir, "kanban_14_plan.png")
	click("tkd-decompose")
	waitFor("decompose result", func() bool { return shows("Result") && shows("failed") })
	click("tkd-specify-all")
	waitFor("specify all", func() bool { return shows("Specifying 1 task") })
	click("tkd-done")

	// Bulk edit.
	click("tk-edit-more")
	waitFor("edit menu", func() bool { return shows("Bulk edit...") })
	h.Click(h.Find(utility.Query{Text: "Bulk edit..."})[0])
	waitFor("bulk dialog", func() bool { return has("tkb-apply") })
	click("tkb-apply")
	waitFor("empty change error", func() bool { return shows("Nothing to change") })
	click("tkb-all")
	fill("tkb-priority", "5")
	pick("tkb-status", "Done")
	waitFor("summary field", func() bool { return has("tkb-summary") && has("tkb-metadata") })
	savePNG(t, h, qaDir, "kanban_15_bulk.png")
	click("tkb-apply")
	waitFor("bulk result", func() bool { return shows("updated") && task(notes).GetTask().GetPriority() == 5 })
	waitFor("refused task to stay selected", func() bool { return shows("1 selected") && !has("tkb-summary") })
	savePNG(t, h, qaDir, "kanban_16_bulk_result.png")

	// Compact 80x24.
	click("tkb-cancel")
	h.Resize(style.Size{W: 80, H: 44})
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "kanban_80x44_inspector.png")
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "kanban_80x24_inspector.png")
	// wheel scrolls down until the control is fully visible.
	wheel := func(id string) {
		t.Helper()
		for range 30 {
			if l := h.Get(utility.Query{ID: id}).Layout(); l.Visible.H > 0 && l.Visible.H == l.Bounds.H {
				return
			}
			h.Wheel(style.Point{X: 40, Y: 20}, style.Point{Y: 1})
			h.Advance(80 * time.Millisecond)
		}
		savePNG(t, h, qaDir, "kanban_failed.png")
		t.Fatalf("%s cannot be scrolled into view", id)
	}
	wheel("tk-rm-" + idea)
	savePNG(t, h, qaDir, "kanban_80x24_archive.png")
	clickID(t, h, "tk-rm-"+idea)
	waitFor("archive confirm", func() bool { return has("kanban-remove-confirm") })
	h.Press("esc")
	waitFor("archive confirm to close", func() bool { return !has("kanban-remove-confirm") })
	wheel("tk-comment-send")
	clickID(t, h, "tk-comment-input")
	h.Type("Needs a cache")
	clickID(t, h, "tk-comment-send")
	waitFor("posted comment", func() bool { return shows("Comments (1)") && shows(": Needs a cache") })
	wheel("tk-comment-send")
	savePNG(t, h, qaDir, "kanban_80x24_comment.png")
	click("tk-edit")
	waitFor("setup tab", func() bool { return has("tkd-assignee") })
	savePNG(t, h, qaDir, "kanban_80x24_setup.png")
	for i, tab := range []string{"links", "files", "context", "plan"} {
		if has("tkd-tab-" + tab) {
			click("tkd-tab-" + tab)
		} else {
			click("tkd-tab-compact")
			h.Press("home")
			for range i + 1 {
				h.Press("down")
			}
			h.Press("enter")
		}
		h.Advance(300 * time.Millisecond)
		savePNG(t, h, qaDir, "kanban_80x24_"+tab+".png")
	}
	click("tkd-done")
	click("tk-edit-more")
	waitFor("edit menu", func() bool { return shows("Setup") })
	savePNG(t, h, qaDir, "kanban_80x24_menu.png")
	h.Press("end")
	h.Press("enter")
	waitFor("bulk dialog", func() bool { return has("tkb-apply") })
	savePNG(t, h, qaDir, "kanban_80x24_bulk.png")
	h.Resize(style.Size{W: 144, H: 44})
	h.Advance(120 * time.Millisecond)
	click("tkb-all")
	click("tkb-archive")
	waitFor("archive confirm", func() bool { return has("tkb-confirm-confirm") })
	savePNG(t, h, qaDir, "kanban_17_bulk_archive.png")
	click("tkb-confirm-confirm")
	waitFor("archive", func() bool {
		return strings.EqualFold(task(notes).GetTask().GetStatus(), "archived") && strings.EqualFold(task(idea).GetTask().GetStatus(), "archived")
	})
	click("tkb-cancel")
	waitFor("bulk dialog closed", func() bool { return !has("tkb-dialog") })

	// Filter: show archived tasks so they can be viewed, reopened, or deleted.
	click("kanban-filter-btn")
	waitFor("filter dialog", func() bool { return has("kanban-filter-archived") })
	click("kanban-filter-archived")
	click("kanban-filter-done")
	waitFor("archived column", func() bool { return shows("Archived") && shows("archived shown") })
	savePNG(t, h, qaDir, "kanban_18_archived_filter.png")
	click("kanban-filter-clear")
	waitFor("filters cleared", func() bool { return !has("kanban-filter-clear") })

	// New task modal: create a task directly in Triage with details and priority.
	click("kanban-add-btn")
	waitFor("new task modal", func() bool { return has("tkc-title") })
	fill("tkc-title", "Draft migration guide")
	fill("tkc-body", "Document breaking changes for v3.")
	fill("tkc-priority", "4")
	click("tkc-start-triage")
	savePNG(t, h, qaDir, "kanban_19_new_task_modal.png")
	click("tkc-submit")
	waitFor("new triage task created", func() bool { return !has("tkc-dialog") && shows("Draft migration guide") })
}
