package storage

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/protobuf/proto"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// upkeepTask is a maintenance task for the store.
type upkeepTask struct {
	id, title, about string
	task             sessionsv1.Task
	start            *sessionsv1.MaintainRequest // Default options
	fields           []string                    // Options the user can set
	files            []string                    // Options with file paths on the server's computer. They show only when the client runs there too.
	look             *sessionsv1.MaintainRequest // Options for a preview without changes. Nil means the task has no preview.
	confirm          string                      // Question to ask before making changes. When it is empty, the task runs right away.
	tone             style.Tone
}

// upkeepTasks returns the tasks, most useful first.
func upkeepTasks() []upkeepTask {
	dry := &sessionsv1.MaintainRequest{DryRun: true}
	return []upkeepTask{
		{id: "repair", title: kit.T("Check and repair the store"), task: sessionsv1.Task_TASK_REPAIR,
			about: kit.T("Finds damage in the database and its search index, and repairs it. Every session is kept."),
			start: &sessionsv1.MaintainRequest{Backup: true}, fields: []string{"backup", "force"},
			look:    &sessionsv1.MaintainRequest{CheckOnly: true},
			confirm: kit.T("Repair the store? A copy of the database is made first.")},
		{id: "optimize", title: kit.T("Compact the store"), task: sessionsv1.Task_TASK_OPTIMIZE, fields: []string{"force"},
			about: kit.T("Merges the search index and gives free space back to the disk.")},
		{id: "rebuild", title: kit.T("Rebuild the search index"), task: sessionsv1.Task_TASK_OPTIMIZE_STORAGE,
			fields: []string{"no_vacuum", "force"}, look: dry,
			about:   kit.T("Rebuilds the search index in a smaller layout, then compacts the store."),
			confirm: kit.T("Rebuild the search index? Searches find fewer results until it is done.")},
		{id: "sweep", title: kit.T("Delete abandoned empty sessions"), task: sessionsv1.Task_TASK_SWEEP_EMPTY, look: dry, tone: style.Danger,
			about:   kit.T("Deletes empty sessions that clients left behind, and day-old empty sessions from scheduled jobs, boards and subagents."),
			confirm: kit.T("Delete the abandoned empty sessions? They do not have any messages.")},
		{id: "empty", title: kit.T("Delete all empty sessions"), task: sessionsv1.Task_TASK_DELETE_EMPTY, look: dry, tone: style.Danger,
			about:   kit.T("Deletes every ended session without messages. Archived and pinned sessions are kept."),
			confirm: kit.T("Delete every ended session without messages? Archived and pinned sessions are kept.")},
		{id: "retitle", title: kit.T("Name sessions after their first message"), task: sessionsv1.Task_TASK_RETITLE_SKILLS, look: dry,
			about:   kit.T("Finds sessions named after the skill they started with and gives them new titles. Titles you chose are kept."),
			confirm: kit.T("Give new titles to sessions named after a skill?")},
		{id: "orphans", title: kit.T("Restore lost chats"), task: sessionsv1.Task_TASK_ORPHANS, look: dry, fields: []string{"gap_seconds"},
			about:   kit.T("Finds continued chat app sessions that lost their chat and reconnects them."),
			confirm: kit.T("Reconnect the sessions that lost their chat?")},
		{id: "markers", title: kit.T("Clear tool markers from replies"), task: sessionsv1.Task_TASK_BARE_MARKERS, look: dry,
			start: &sessionsv1.MaintainRequest{Backup: true}, fields: []string{"backup"},
			about:   kit.T("Some models write a marker as text next to a tool call. This clears such text from stored replies."),
			confirm: kit.T("Clear the markers from the stored replies? A copy of the database is made first.")},
		{id: "journal", title: kit.T("Change the store's journal"), task: sessionsv1.Task_TASK_JOURNAL_MODE,
			start: &sessionsv1.MaintainRequest{Mode: "wal"}, fields: []string{"mode", "force"}, files: []string{"path"},
			about: kit.T("Switches between the write-ahead log, which is faster, and the rollback journal, which network drives need.")},
		{id: "recover", title: kit.T("Recover a damaged store"), task: sessionsv1.Task_TASK_RECOVER,
			start: &sessionsv1.MaintainRequest{ChunkSize: 1000}, fields: []string{"check_only", "allow_partial", "chunk_size"},
			files: []string{"path", "output", "work_dir", "report"}, look: &sessionsv1.MaintainRequest{CheckOnly: true},
			about: kit.T("Copies the readable sessions from a damaged file into a new file. The damaged file is not changed.")},
	}
}

// taskNamed returns the task with an ID.
func taskNamed(id string) upkeepTask {
	for _, t := range upkeepTasks() {
		if t.id == id {
			return t
		}
	}
	return upkeepTask{}
}

// upkeepProps are the props of upkeep.
type upkeepProps struct {
	profile  string
	selected *state.Store[string] // Selected task
}

// upkeep is a table with the maintenance tasks. The user can run a task with its default options or change them first.
var upkeep = component.New(func(c *state.Ctx, props upkeepProps) element.Node {
	env := kit.Use(c)
	all := upkeepTasks()
	selected := rowsOf(c, props.selected, all, func(t upkeepTask) string { return t.id })
	chosen := taskNamed(kit.Or(selected.Get(), all[0].id))
	return kit.Body(kit.BodyProps{Plain: true, About: kit.T("Tasks that keep the store healthy and small. \"Preview\" does not change anything.")},
		focused(kit.Table(kit.TableProps[upkeepTask]{
			Label: kit.T("Upkeep"), Items: all, Key: func(t upkeepTask) string { return t.id }, Selected: selected, NoSort: true,
			Columns: []kit.Column[upkeepTask]{
				{Title: kit.T("Task"), Width: style.Fr(2), Text: func(t upkeepTask) string { return t.title }},
				{Title: kit.T("Description"), Width: style.Fr(3), Quiet: true, Text: func(t upkeepTask) string { return t.about }},
			},
			OnOpen: func(t upkeepTask) { askUpkeep(env, props.profile, t) },
			Actions: func(t upkeepTask) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Preview"), Key: "l", Hidden: t.look == nil || t.id == "recover", Do: func() {
						runUpkeep(env, props.profile, t, t.look, nil)
					}},
					{Label: kit.T("Run"), Key: "g", Primary: true, Tone: t.tone, Confirm: t.confirm, Hidden: t.id == "recover" || t.id == "journal",
						Do: func() { runUpkeep(env, props.profile, t, nil, nil) }},
					{Label: kit.T("With options"), Key: "o", Do: func() { askUpkeep(env, props.profile, t) }},
				}
			},
		})),
		kit.Quiet(chosen.about),
	)
})

// askUpkeep asks for a task's options and runs it with them.
func askUpkeep(env *kit.Env, profile string, t upkeepTask) {
	request := &sessionsv1.MaintainRequest{}
	if t.start != nil {
		proto.Merge(request, t.start)
	}
	only := append([]string(nil), t.fields...)
	if t.look.GetDryRun() {
		only = append([]string{"dry_run"}, only...)
		request.DryRun = true
	}
	if t.look.GetCheckOnly() && t.id != "recover" {
		only = append([]string{"check_only"}, only...)
	}
	if here(env) {
		only = append(append([]string(nil), t.files...), only...)
	}
	env.Ask(t.title, kit.FormProps{
		Message: request, Only: only, Yes: kit.T("Run"), Tone: t.tone,
		Labels: map[string]string{
			"dry_run": kit.T("Preview only"), "check_only": kit.T("Only check"), "backup": kit.T("Copy the database first"),
			"force": kit.T("Run even while another program has the store open"), "no_vacuum": kit.T("Keep the current file size"),
			"gap_seconds": kit.T("Seconds between a chat's sessions"), "mode": kit.T("Journal"), "path": kit.T("Database file"),
			"output": kit.T("New file"), "work_dir": kit.T("Folder for temporary files"), "report": kit.T("Report file"),
			"allow_partial": kit.T("Accept incomplete sessions"), "chunk_size": kit.T("Rows per step"),
		},
		Hints: map[string]string{
			"dry_run":       kit.T("Turn this off to make the changes."),
			"force":         kit.T("Another icebath program that writes to the store may have to wait until the task is done."),
			"path":          kit.T("A file on the server's computer. If you leave it empty, the task uses the store itself."),
			"output":        kit.T("The file for the recovered sessions. You do not need it for a check."),
			"backup":        kit.T("The copy is saved next to the database."),
			"no_vacuum":     kit.T("The freed space stays in the file for new sessions."),
			"check_only":    kit.T("Shows the problems without changing anything."),
			"gap_seconds":   kit.T("The maximum time between two sessions in the same chat. If you leave it empty, it is 15 minutes."),
			"mode":          kit.T("The write-ahead log is faster. The rollback journal also works on network drives."),
			"work_dir":      kit.T("It needs room for a copy of the damaged file."),
			"report":        kit.T("A JSON file that lists the recovered and lost data."),
			"allow_partial": kit.T("Recovers a session even if some of its messages cannot be read."),
			"chunk_size":    kit.T("The number of rows written to the new file in each step."),
		},
		Choices: map[string][]kit.Choice{"mode": {
			{Value: "wal", Label: kit.T("Write-ahead log")}, {Value: "delete", Label: kit.T("Rollback journal")},
		}},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			r := m.(*sessionsv1.MaintainRequest)
			for _, path := range []*string{&r.Path, &r.Output, &r.WorkDir, &r.Report} {
				*path = serverPath(env, *path)
			}
			startUpkeep(env, profile, t, r, nil)
			return nil
		},
	})
}

// runUpkeep runs a task with its default options, or with the options in with when it is not nil. It calls done after the task ends.
func runUpkeep(env *kit.Env, profile string, t upkeepTask, with *sessionsv1.MaintainRequest, done func()) {
	request := &sessionsv1.MaintainRequest{}
	if t.start != nil {
		proto.Merge(request, t.start)
	}
	if with != nil {
		request = proto.CloneOf(with)
	}
	startUpkeep(env, profile, t, request, done)
}

// startUpkeep runs a task and shows its output. When another program has the store open, it asks whether to run the task anyway.
func startUpkeep(env *kit.Env, profile string, t upkeepTask, request *sessionsv1.MaintainRequest, done func()) {
	request.Task, request.Profile = t.task, profile
	held := false
	title := t.title
	if request.GetDryRun() || request.GetCheckOnly() {
		title = kit.T("%s (no changes)", t.title)
	}
	env.Task(kit.Task{
		Title: title,
		Run: func(ctx context.Context, log *kit.Log) error {
			log.Progress(kit.T("Working on the store"), 0, 0)
			last, err := env.Client.MaintainSessions(ctx, request, func(r *sessionsv1.MaintainResponse) {
				// A failed task's last message is the error, which the task dialog already shows.
				if text := strings.TrimSpace(r.GetLine()); text != "" && !(r.GetDone() && r.GetFailed()) {
					log.Say(toneOf(r.GetTone()), text)
				}
			})
			held = last.GetHeld()
			if err != nil {
				return err
			}
			if last.GetFailed() {
				return errors.New(kit.Or(last.GetLine(), kit.T("The task failed.")))
			}
			if request.GetDryRun() && !last.GetUnneeded() {
				log.Quiet(kit.T("Nothing was changed. Run the task to make these changes."))
			}
			return nil
		},
		Done: func(error) {
			if done != nil {
				done()
			}
			if held && !request.GetForce() {
				env.Confirm(kit.Confirmation{
					Title: t.title, Tone: style.Warning, Yes: kit.T("Run it anyway"),
					Body: kit.T("Another icebath program has the store open. If the task runs anyway, that program may have to wait until it is done."),
					Run: func(context.Context) error {
						again := proto.CloneOf(request)
						again.Force = true
						startUpkeep(env, profile, t, again, done)
						return nil
					},
				})
			}
		},
	})
}
