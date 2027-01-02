package tui_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	worktreesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// TestQAProjects drives the Projects and Worktrees sections against an isolated server and a scratch git repository.
func TestQAProjects(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := filepath.Join(home, "code", "api")
	other := filepath.Join(home, "code", "web")
	docs := filepath.Join(home, "code", "docs")
	for _, dir := range []string{repo, other, docs} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{repo, other} {
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/api\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{
			{"init", "-q", "-b", "main"},
			{"add", "."},
			{"-c", "user.name=qa", "-c", "user.email=qa@example.com", "commit", "-q", "-m", "init"},
		} {
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
	}
	t.Chdir(repo)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	svcs := runtime.Services()

	if _, err := runtime.Client().SaveSettings(ctx, icebath.SettingsSave{
		Values: []icebath.SettingValue{{Key: "projects.roots", Value: []string{filepath.Join(home, "code")}}},
	}); err != nil {
		t.Fatalf("scan roots: %v", err)
	}
	var transcripts []*sessionsv1.Transcript
	for i, s := range []struct{ title, dir string }{{"fix-login-redirect", repo}, {"write-docs", docs}, {"rate-limits", repo}} {
		transcripts = append(transcripts, &sessionsv1.Transcript{
			Session: &sessionsv1.Session{Title: s.title, Directory: s.dir, Source: "cli",
				Created: timestamppb.New(time.Now().Add(-time.Duration(i+1) * time.Hour)), Updated: timestamppb.New(time.Now().Add(-time.Duration(i+1) * time.Hour))},
			Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "Please " + s.title}},
		})
	}
	imported, err := svcs.Sessions.Import(ctx, &sessionsv1.ImportRequest{Transcripts: transcripts})
	if err != nil {
		t.Fatalf("import sessions: %v", err)
	}
	sid := imported.GetIds()[0]
	runtime.OpenSession(sid)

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

	shown := func(q utility.Query) bool { return len(h.Find(q)) > 0 }
	wait := func(q utility.Query) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !shown(q) {
			if time.Now().After(deadline) {
				savePNG(t, h, qaDir, "projects_failed.png")
				t.Fatalf("not shown: %+v", q)
			}
			time.Sleep(20 * time.Millisecond)
			h.Advance(20 * time.Millisecond)
		}
		h.Advance(60 * time.Millisecond)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				savePNG(t, h, qaDir, "projects_failed.png")
				t.Fatalf("timed out: %s", what)
			}
			time.Sleep(30 * time.Millisecond)
			h.Advance(30 * time.Millisecond)
		}
		// The server is ahead of the screen by one reload, and a toast can cover the next button.
		time.Sleep(1200 * time.Millisecond)
		h.Advance(6 * time.Second)
	}
	click := func(id string) {
		t.Helper()
		wait(utility.Query{ID: id})
		h.Act(func() { h.Find(utility.Query{ID: id})[0].ScrollIntoView(style.Center) })
		h.Advance(500 * time.Millisecond)
		clickID(t, h, id)
	}
	typeIn := func(id, text string) {
		t.Helper()
		click(id)
		h.Type(text)
		h.Advance(40 * time.Millisecond)
	}
	settle := func() { h.Advance(6 * time.Second) }
	project := func(name string) *projectsv1.Project {
		list, err := svcs.Projects.List(ctx, &projectsv1.ListRequest{Archived: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range list.GetProjects() {
			if p.GetName() == name {
				return p
			}
		}
		return nil
	}
	folder := func() string {
		got, err := svcs.Sessions.Get(ctx, &sessionsv1.GetRequest{Id: sid})
		if err != nil {
			t.Fatal(err)
		}
		return got.GetSession().GetDirectory()
	}

	// Opening a session and moving one go to Chat, so the test comes back to Projects afterwards.
	toProjects := func() {
		click("hdr-search")
		h.Type("Projects")
		h.Press("enter")
		wait(utility.Query{ID: "proj-new-name"})
	}
	toProjects()
	typeIn("proj-new-name", "API")
	click("proj-create-btn")
	until("project created", func() bool { return project("API") != nil })
	api := project("API").GetId()
	wait(utility.Query{ID: "proj-open-" + api})
	wait(utility.Query{ID: "proj-clear-default"})
	settle()
	wait(utility.Query{Text: "Session folder"})
	savePNG(t, h, qaDir, "projects_list.png")

	// Folders: AddFolder, Label, MainFolder, RemoveFolder
	click("proj-open-" + api)
	typeIn("proj-folder-path", other)
	typeIn("proj-folder-label", "web")
	click("proj-folder-add")
	until("folder added", func() bool { return len(project("API").GetFolders()) == 2 })
	click("proj-folder-0")
	typeIn("proj-label-input", "api")
	savePNG(t, h, qaDir, "projects_label.png")
	click("proj-label-save")
	until("label saved", func() bool { return project("API").GetFolders()[0].GetLabel() == "api" })
	wait(utility.Query{ID: "proj-folder-1-more"})
	settle()
	savePNG(t, h, qaDir, "projects_folders.png")
	click("proj-folder-1-more")
	wait(utility.Query{ID: "proj-folder-1-list"})
	savePNG(t, h, qaDir, "projects_folder_menu.png")
	h.Press("enter")
	until("main folder changed", func() bool { return project("API").GetFolders()[0].GetPath() == other })
	wait(utility.Query{ID: "proj-folder-0-more"})
	click("proj-folder-0-more")
	h.Press("enter")
	wait(utility.Query{ID: "proj-folder-rm-confirm-confirm"})
	savePNG(t, h, qaDir, "projects_remove_confirm.png")
	click("proj-folder-rm-confirm-confirm")
	until("folder removed", func() bool { return len(project("API").GetFolders()) == 1 })

	// Sessions
	click("proj-tab-sessions")
	wait(utility.Query{ID: "proj-sess-" + sid})
	settle()
	savePNG(t, h, qaDir, "projects_sessions.png")
	click("proj-sess-" + imported.GetIds()[2])
	until("session opened", func() bool { return runtime.ActiveSessionID() == imported.GetIds()[2] })
	runtime.OpenSession(sid)
	toProjects()
	click("proj-open-" + api)

	// Boards: Bind
	click("proj-tab-boards")
	boards, err := svcs.Kanban.Boards(ctx, &kanbanv1.BoardsRequest{})
	if err != nil || len(boards.GetBoards()) == 0 {
		t.Fatalf("boards: %v", err)
	}
	click("proj-board-" + boards.GetBoards()[0].GetSlug())
	until("board bound", func() bool { return len(project("API").GetBoards()) == 1 })
	settle()
	savePNG(t, h, qaDir, "projects_boards.png")

	// Settings: Change, Facts, Locate
	click("proj-tab-settings")
	typeIn("proj-edit-desc", "Public HTTP API")
	click("proj-edit-save")
	until("description saved", func() bool { return project("API").GetDescription() == "Public HTTP API" })
	wait(utility.Query{Text: "go.mod"})
	settle()
	savePNG(t, h, qaDir, "projects_settings.png")
	click("proj-dialog-close")

	// Repos: scan, then create a project from a repository
	click("proj-repos-btn")
	wait(utility.Query{ID: "proj-repos-settings"})
	click("proj-repos-scan")
	wait(utility.Query{Text: "~/code/web"})
	settle()
	savePNG(t, h, qaDir, "projects_repos.png")
	typeIn("proj-repo-filter", "web")
	var add string
	for _, id := range []string{"proj-repo-add-0", "proj-repo-add-1", "proj-repo-add-2"} {
		if shown(utility.Query{ID: id}) {
			add = id
		}
	}
	click(add)
	until("project from repository", func() bool { return project("web") != nil })
	web := project("web").GetId()
	click("proj-repos-done")

	// Tree node outside a project
	wait(utility.Query{Text: "Other folders"})
	click("proj-open-" + web)

	// Enter, Archive, Restore, Delete
	click("proj-enter")
	until("session moved", func() bool { return folder() == other })
	toProjects()
	click("proj-open-" + web)
	click("proj-archive")
	savePNG(t, h, qaDir, "projects_archive_confirm.png")
	click("proj-archive-confirm-confirm")
	until("archived", func() bool { return project("web").GetArchived() })
	click("proj-restore")
	until("restored", func() bool { return !project("web").GetArchived() })
	click("proj-archive")
	click("proj-archive-confirm-confirm")
	until("archived again", func() bool { return project("web").GetArchived() })
	if shown(utility.Query{ID: "proj-folder-add"}) {
		t.Fatal("archived project should not allow adding folders")
	}
	if !shown(utility.Query{ID: "proj-dialog-done"}) {
		t.Fatal("project dialog should include a Close button")
	}
	click("proj-dialog-close")
	settle()
	savePNG(t, h, qaDir, "projects_archived.png")
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(100 * time.Millisecond)
	h.Act(func() { h.Find(utility.Query{ID: "proj-create-btn"})[0].ScrollIntoView(style.Center) })
	savePNG(t, h, qaDir, "projects_80x24.png")
	click("proj-open-" + api)
	wait(utility.Query{ID: "proj-folder-0"})
	savePNG(t, h, qaDir, "projects_dialog_80x24.png")
	click("proj-dialog-close")
	h.Resize(style.Size{W: 144, H: 44})
	h.Advance(100 * time.Millisecond)
	click("proj-open-" + web)
	click("proj-delete")
	click("proj-delete-confirm-confirm")
	until("deleted", func() bool { return project("web") == nil })

	click("proj-open-" + api)
	click("proj-enter")
	until("session back", func() bool { return folder() == repo })
	toProjects()

	// Worktrees: Status and Create
	owned := func() []*worktreesv1.OwnedTree {
		got, err := svcs.Worktrees.Owned(ctx, &worktreesv1.OwnedRequest{SessionId: sid})
		if err != nil {
			t.Fatal(err)
		}
		return got.GetTrees()
	}
	audit := func() *worktreesv1.AuditResponse {
		got, err := svcs.Worktrees.Audit(ctx, &worktreesv1.AuditRequest{Directory: repo})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	click("work-tab-files")
	click("wt-new")
	typeIn("wt-new-name", "retry-logic")
	wait(utility.Query{Text: "Repository: "})
	savePNG(t, h, qaDir, "worktrees_new.png")
	click("wt-new-submit")
	until("worktree created", func() bool { return len(audit().GetTrees()) == 1 })
	wait(utility.Query{ID: "wt-open-1"})
	wait(utility.Query{ID: "wt-session-new"})
	settle()
	savePNG(t, h, qaDir, "worktrees_list.png")

	// State and Enter
	first := audit().GetTrees()[0].GetPath()
	if err := os.WriteFile(filepath.Join(first, "notes.txt"), []byte("draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	click("wt-open-1")
	wait(utility.Query{Text: "uncommitted changes"})
	savePNG(t, h, qaDir, "worktrees_dialog.png")
	click("wt-enter")
	until("session entered", func() bool { return folder() == first && len(owned()) == 1 })
	toProjects()
	click("work-tab-files")
	click("wt-open-1")
	until("worktree dialog state loaded", func() bool {
		return shown(utility.Query{ID: "wt-choice-archive"}) && !shown(utility.Query{Text: "Checking worktree..."})
	})

	// Settle with archive, Recreate, Restore
	click("wt-choice-archive")
	wait(utility.Query{Text: "Saves its work to an archive"})
	click("wt-settle")
	savePNG(t, h, qaDir, "worktrees_archive_confirm.png")
	click("wt-settle-confirm-confirm")
	until("archived", func() bool { return len(audit().GetArchives()) == 1 })
	wait(utility.Query{ID: "wt-restore-0"})
	click("wt-recreate")
	until("recreated", func() bool { return owned()[0].GetPresent() })
	settle()
	savePNG(t, h, qaDir, "worktrees_session.png")
	click("wt-restore-0")
	wait(utility.Query{ID: "wt-restore-path"})
	h.Type("-restored")
	savePNG(t, h, qaDir, "worktrees_restore.png")
	click("wt-restore-submit")
	until("restored", func() bool {
		_, err := os.Stat(filepath.Join(first+"-restored", "notes.txt"))
		return err == nil
	})

	// Open: new worktree for the session (navigates to Chat on success).
	click("wt-session-new")
	typeIn("wt-new-name", "session-tree")
	click("wt-new-submit")
	until("session worktree", func() bool { return len(owned()) == 2 && filepath.Base(folder()) == "session-tree" })
	if err := os.WriteFile(filepath.Join(folder(), "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	toProjects()
	click("work-tab-files")
	settle()

	// Finish
	click("wt-finish")
	wait(utility.Query{ID: "wt-finish-choice-1"})
	savePNG(t, h, qaDir, "worktrees_finish.png")
	click("wt-finish-submit")
	click("wt-finish-confirm-confirm")
	wait(utility.Query{Text: "Kept due to unsaved changes"})
	settle()
	savePNG(t, h, qaDir, "worktrees_finish_pending.png")
	click("wt-finish-close")
	settle()
	savePNG(t, h, qaDir, "worktrees_done.png")

	// Prune preview dialog
	click("wt-prune")
	wait(utility.Query{ID: "wt-prune-preview"})
	click("wt-prune-preview")
	wait(utility.Query{Text: "Preview (no changes made)"})
	savePNG(t, h, qaDir, "worktrees_prune_preview.png")
	click("wt-prune-cancel")

	// Settle with discard
	list, err := svcs.Worktrees.List(ctx, &worktreesv1.ListRequest{Directory: repo})
	if err != nil {
		t.Fatal(err)
	}
	row := slices.IndexFunc(list.GetLines(), func(ln string) bool { return strings.HasPrefix(ln, first+"-restored ") })
	click(fmt.Sprintf("wt-open-%d", row))
	until("worktree dialog state loaded", func() bool {
		return shown(utility.Query{Text: "retry-logic-restored"}) && shown(utility.Query{ID: "wt-choice-discard"}) && !shown(utility.Query{Text: "Checking worktree..."})
	})
	click("wt-choice-discard")
	savePNG(t, h, qaDir, "worktrees_discard.png")
	click("wt-settle")
	click("wt-settle-confirm-confirm")
	until("discarded", func() bool {
		_, err := os.Stat(first + "-restored")
		return os.IsNotExist(err)
	})
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(100 * time.Millisecond)
	h.Act(func() { h.Find(utility.Query{ID: "wt-new"})[0].ScrollIntoView(style.Center) })
	savePNG(t, h, qaDir, "worktrees_80x24.png")
	click("wt-open-1")
	wait(utility.Query{ID: "wt-choice-auto"})
	wait(utility.Query{Text: "uncommitted changes"})
	savePNG(t, h, qaDir, "worktrees_dialog_80x24.png")
}
