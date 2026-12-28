package kanban

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// held waits until the server reaches a state, advancing the view's clock.
func (w window) held(what string, ok func() bool) {
	w.t.Helper()
	kittest.Settle(w.t, w.Harness, ok)
	if !ok() {
		w.t.Fatalf("waiting for %s\n%s", what, w.Screen().String())
	}
}

func TestParse(t *testing.T) {
	for _, c := range []struct {
		arg  string
		want place
	}{
		{"show t_1", place{Page: pageTask, Tab: tabBoard, Part: partOverview, Ref: "t_1"}},
		{"t_1", place{Page: pageTask, Tab: tabBoard, Part: partOverview, Ref: "t_1"}},
		{"--board home log t_1 --tail 5", place{Page: pageTask, Tab: tabBoard, Part: partLog, Board: "home", Ref: "t_1"}},
		{"runs t_1 --outcome crashed", place{Page: pageTask, Tab: tabBoard, Part: partAttempts, Ref: "t_1"}},
		{"inspect 7", place{Page: pageAttempt, Tab: tabBoard, Run: 7}},
		{"workers", place{Tab: tabWorkers}},
		{"blackboard t_2", place{Tab: tabSwarms, Ref: "t_2"}},
		{"stats --json", place{Tab: tabUpkeep, Part: keepNumbers}},
		{"diag --severity=error", place{Tab: tabUpkeep, Part: keepHealth, Severity: "error"}},
		{"diagnostics --task t_3", place{Page: pageTask, Tab: tabBoard, Part: partOverview, Ref: "t_3"}},
		{"workflow", place{Tab: tabUpkeep, Part: keepPlan}},
		{"subscriptions", place{Tab: tabUpkeep, Part: keepNotices}},
		{"home-channels t_1", place{Page: pageTask, Tab: tabBoard, Part: partNotices, Ref: "t_1"}},
		{"boards --all", place{Tab: tabBoards, All: true}},
	} {
		got := parse(c.arg)
		if got.Page != c.want.Page || got.Tab != c.want.Tab || got.Part != c.want.Part || got.Board != c.want.Board || got.Ref != c.want.Ref ||
			got.Run != c.want.Run || got.Severity != c.want.Severity || got.All != c.want.All {
			t.Errorf("parse(%q) = %+v, want %+v", c.arg, got, c.want)
		}
	}
	if f := parse(`list --assignee "the painter" --mine --sort title`).Filter; f.GetAssignee() != "the painter" || !f.GetMine() || f.GetSort() != "title" {
		t.Errorf("the list filter is %v", f)
	}
	if e := parse("events t_1 --kinds created,edited --after 4").Events; e.GetTask() != "t_1" || len(e.GetKinds()) != 2 || e.GetAfter() != 4 {
		t.Errorf("the events filter is %v", e)
	}
	d := parse(`create Paint it --body "Two coats" --workspace worktree:/src --parent a --parent b`).Draft
	if d.Title != "Paint it" || d.Body != "Two coats" || d.Kind != workWorktree || d.Path != "/src" || !slices.Equal(d.Parents, []string{"a", "b"}) {
		t.Errorf("the draft is %+v", d)
	}
}

func TestMoves(t *testing.T) {
	env := kittest.Start(t, Views()...)
	fence := made(t, env, "Paint the fence", nil)
	w := open(t, env, "", wide)
	w.see("Paint the fence")

	// Blocking asks for a reason, and the board follows the task to its lane.
	w.Press("m")
	w.see("Request review")
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.see("waiting on a person")
	w.see("Waits for")
	w.write("Why", "Which green?")
	w.print()
	w.press("Block")
	w.see("Blocked 1")
	w.print()

	// The first reachable lane on the left is Ready, which unblocks the task.
	w.Press("<")
	w.see("Answer")
	w.press("Unblock")
	w.held("the task to be ready", func() bool { return read(t, env, fence.GetId()).GetTask().GetStatus() == "ready" })

	// Claiming the task by hand starts it, and a heartbeat extends the claim.
	w.see("Ready 1")
	w.Press(">")
	w.see("Claim duration")
	w.press("Claim")
	w.see("You claimed the task")
	w.print()
	w.Press("esc")
	w.see("Running 1")
	w.Press("enter")
	w.see("is running")
	w.Press("h")
	w.see("Update the board")
	w.Type("Half of it")
	w.Press("enter")
	w.see("Last heartbeat")
	w.print()

	// The attempt and its worker.
	w.tab("Work")
	w.see("In progress")
	w.print()
	w.list("Attempts")
	w.Press("enter")
	w.see("Worker status")
	w.print()
	w.Press("u")
	w.see("Stop attempt")
	w.Type("Wrong green")
	w.Press("enter")
	w.held("the attempt to end", func() bool { return read(t, env, fence.GetId()).GetTask().GetStatus() == "ready" })
	w.gone("Worker status")
	w.print()
	env.Back()

	// The attempts filter, the log and the context.
	w.tab("Work")
	w.see("Stopped")
	w.Press("f")
	w.see("Still running")
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.see("No attempts have this outcome.")
	w.tab("Log")
	w.see("has no log yet")
	w.tab("Context")
	w.see("A worker reads this")
	w.see("Copy")
	w.print()

	// Completing the task, and its result.
	w.tab("Overview")
	w.see("Setup")
	w.Press("m")
	w.see("Complete")
	for range 4 {
		w.Press("down")
	}
	w.Press("enter")
	w.see("Resolution")
	w.write("Result", "It is green.")
	w.print()
	w.press("Complete")
	w.see("Change the result")
	w.see("It is green.")
	w.Press("n")
	w.see("A summary for the tasks")
	w.write("Summary", "Green, two coats.")
	w.press("Save")
	w.gone("A summary for the tasks")
	w.see("Green, two coats.")
	w.print()

	// The task is archived, then deleted.
	w.Press("d")
	w.see("You can reopen the task")
	w.Press("y")
	w.see("Delete for good")
	w.Press("d")
	w.see("are deleted too")
	w.Press("y")
	w.see("No tasks.")
	w.gone("Paint the fence")
}

func TestTask(t *testing.T) {
	env := kittest.Start(t, Views()...)
	fence := made(t, env, "Paint the fence", nil)
	brushes := made(t, env, "Buy some brushes", nil)
	w := open(t, env, "show "+fence.GetId(), wide)
	w.see("Setup")

	w.Press("e")
	w.see("May write to")
	w.write("Title", " green")
	w.write("Details", "Two coats.")
	w.print()
	w.Press("ctrl+s")
	w.see("Two coats.")
	w.see("Setup")

	w.Press("g")
	w.see("worker takes the task")
	w.print()
	w.Press("esc")
	w.Press("o")
	w.see("The next attempt at the task uses this model")
	w.write("Model", "model-a")
	w.press("Save")
	w.gone("The next attempt at the task uses this model")
	w.see("model-a")
	w.print()
	w.Press("w")
	w.see("The next attempt at the task uses this workspace")
	w.print()
	w.press("Save")
	w.gone("The next attempt at the task uses this workspace")
	w.Press("t")
	w.see("Estimate")
	w.gone("The helper model is making")
	w.print()
	w.Press("esc")

	w.tab("Comments")
	w.see("There are no comments")
	w.Press("a")
	w.see("The task's worker reads it")
	w.write("Comment", "Not on a rainy day.")
	w.press("Comment")
	w.see("Not on a rainy day.")
	w.print()

	w.tab("Links")
	w.see("does not wait for any other task")
	w.Press("a")
	w.see("Buy some brushes")
	w.Press("enter")
	w.see("Waits for")
	w.held("the link", func() bool { return len(read(t, env, fence.GetId()).GetParents()) == 1 })
	w.print()
	w.Press("d")
	w.see("longer wait for each other")
	w.Press("y")
	w.see("does not wait for any other task")
	w.held("the link to go", func() bool { return len(read(t, env, brushes.GetId()).GetChildren()) == 0 })

	// A file is attached to the task and saved back to this computer.
	path := filepath.Join(env.Folder, "color.txt")
	if err := os.WriteFile(path, []byte("RAL 6005"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.tab("Files")
	w.see("No files are attached")
	w.Press("a")
	w.see("color.txt")
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.press("Choose")
	w.see("The file's name on the task")
	w.print()
	w.press("Attach")
	w.see("8 bytes")
	w.print()
	w.Press("o")
	w.see("RAL 6005")
	w.Press("esc")
	w.Press("k")
	w.see("Save color.txt")
	w.print()
	w.press("Save")
	w.see("Saved")
	if saved, err := os.ReadFile(filepath.Join(env.Folder, "color-2.txt")); err != nil || string(saved) != "RAL 6005" {
		t.Fatalf("the saved file has %q: %v", saved, err)
	}
	w.Press("d")
	w.see("The board's copy")
	w.Press("y")
	w.see("No files are attached")

	w.tab("Events")
	w.see("File attached")
	w.print()
	w.list("Events")
	w.Press("enter")
	w.see("Number")
	w.Press("esc")
	w.tab("Notices")
	w.see("Nobody is notified.")
	w.see("No chat app has a home channel")
	w.print()
}

func TestSwarm(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "swarm", wide)
	w.see("There are no swarms")
	w.Press("a")
	w.see("A swarm needs at least one worker")
	w.Press("g")
	w.see("the swarm should achieve")
	w.write("Goal", "Paint the whole house")
	w.press("Save")
	w.see("Paint the whole house")
	w.Press("a")
	w.see("This worker's task")
	w.write("Task", "Paint the roof")
	w.press("Save")
	w.see("Paint the roof")
	w.print()
	w.Press("s")
	w.see("profile")
	w.print()

	request := &kanbanv1.SwarmRequest{Goal: "Paint the house", Verifier: "default", Synthesizer: "default",
		Workers: []*kanbanv1.SwarmWorker{{Profile: "default", Title: "Paint the door"}}}
	if _, err := (desk{env: env}).client().Swarm(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	env.Back()
	w.see("topology")
	w.Press("p")
	w.see("Other workers look up the value")
	w.write("Name", "color")
	w.write("Value", "green")
	w.print()
	w.press("Write")
	w.see("color")
	w.print()
}

func TestTabs(t *testing.T) {
	env := kittest.Start(t, Views()...)
	made(t, env, "Paint the fence", nil)
	made(t, env, "An idea", func(r *kanbanv1.SaveRequest) { r.Triage = true })
	w := open(t, env, "", wide)
	w.see("Paint the fence")

	w.tab("Workers")
	w.see("No worker is busy")
	w.Press("w")
	w.see("Board file")
	w.print()
	w.Press("esc")
	w.Press("s")
	w.see("Only show what would start")
	w.press("Start")
	w.see("Done in")
	w.print()
	w.press("Close")

	w.tab("Events")
	w.see("Created")
	w.print()
	w.Press("k")
	w.see("The task was added to the board.")
	w.Press("esc")
	w.Press("f")
	w.see("show all kinds of events")
	w.print()
	w.write("Task", "nothing")
	w.press("Show")
	w.see("Nothing has happened here")
	w.Press("l")
	w.see("Created")
	w.Press("p")
	w.Advance(0)

	// The board cannot continue from a cursor past the newest event. The list reports that before it continues.
	env.Open("kanban", "events --after 999")
	w.see("Earlier events are gone")
	made(t, env, "Varnish the door", nil)
	w.see("Varnish the door")
	w.print()

	w.tab("Upkeep")
	w.see("Longest wait")
	w.print()
	w.tab("Health")
	w.see("May take tasks")
	w.Press("p")
	w.see("A copy of the file")
	w.Press("y")
	w.see("Done in")
	w.print()
	w.press("Close")
	w.Press("g")
	w.see("Days to keep events")
	w.press("Clean up")
	w.see("deleted")
	w.see("Done in")
	w.press("Close")
	w.Press("t")
	w.see("Read more")
	w.print()
	w.Resize(narrow)
	w.print()
	w.Resize(wide)
	env.Back()
	w.tab("Upkeep")
	w.see("Longest wait")
	w.tab("Planning")
	w.see("Task move")
	w.print()
	w.Press("e")
	w.see("This applies to all boards")
	w.print()
	w.press("Save")
	w.gone("This applies to all boards")
	w.Press("p")
	w.see("Run in the background")
	w.press("Start")
	w.see("was not changed")
	w.print()
}

func TestNotices(t *testing.T) {
	env := kittest.Start(t, Views()...)
	fence := made(t, env, "Paint the fence", nil)
	d := desk{env: env}
	request := &kanbanv1.SubscribeRequest{Id: fence.GetId(), App: "webhook", Chat: "https://example.com/hooks/42"}
	if _, err := d.client().Subscribe(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "subscriptions", wide)
	w.see("webhook:https")
	w.print()
	w.Press("d")
	w.see("Stop notifying webhook")
	w.Press("y")
	w.see("Nobody is notified.")
}

func TestBoards(t *testing.T) {
	env := kittest.Start(t, Views()...)
	made(t, env, "Paint the fence", nil)
	w := open(t, env, "boards", wide)
	w.see("Short name")
	w.Press("a")
	w.see("Lowercase letters")
	w.write("Short name", "garden")
	w.write("Name", "The garden")
	w.print()
	w.press("Save")
	w.see("The garden")
	w.Press("r")
	w.print()
	w.Press("i")
	w.see("Tasks, including the archive")
	w.print()
	w.Press("esc")

	// A board is exported, then imported from its archive.
	w.Press("o")
	w.see("Leave out the tasks' files")
	folder := t.TempDir()
	w.write("Destination", folder)
	w.press("Export")
	w.see("Done in")
	w.print()
	w.press("Close")
	found, _ := filepath.Glob(filepath.Join(folder, "*"))
	if len(found) != 1 {
		t.Fatalf("the export left %v", found)
	}
	content, err := os.ReadFile(found[0])
	if err != nil {
		t.Fatal(err)
	}
	desk{env: env}.bringAs(&kanbanv1.ImportBoardRequest{Content: content}, func(string) {})
	w.see("the name from the archive")
	w.press("Import")
	w.see("Done in")
	w.print()
	w.press("Close")
	w.see("default-2")
	w.list("Boards")

	// The new board shows, becomes the default, is archived and is deleted.
	w.Press("down")
	w.Press("down")
	w.print()
	w.Press("u")
	w.held("another default", func() bool {
		r, err := desk{env: env}.client().Boards(context.Background(), &kanbanv1.BoardsRequest{})
		return err == nil && r.GetCurrent() != "default"
	})
	w.Press("d")
	w.see("You can restore it")
	w.Press("y")
	w.gone("The garden")
	w.Press("v")
	w.see("Archived")
	w.print()
	w.list("Boards")
	for range 3 {
		w.Press("down")
	}
	w.Press("u")
	w.see("Restored")
	w.gone("Archived")
	w.Press("b")
	w.see("Switch board")
	w.print()
}

func TestBulkAndSizes(t *testing.T) {
	env := kittest.Start(t, Views()...)
	fence := made(t, env, "Paint the fence", func(r *kanbanv1.SaveRequest) { r.Priority = proto.Int32(2) })
	made(t, env, "Buy some brushes", nil)
	w := open(t, env, "", narrow)
	w.see("Buy some brushes")
	w.Press("x")
	w.see("Change 1 marked task")
	w.Press("down")
	w.Press("x")
	w.see("Change 2 marked tasks")
	w.print()
	w.Press("w")
	w.see("keep the tasks in their lanes")
	w.write("Priority", "7")
	w.press("Change 2 tasks")
	w.held("the new priority", func() bool { return read(t, env, fence.GetId()).GetTask().GetPriority() == 7 })
	w.see("P7")
	w.gone("marked task")

	w.Press("f")
	w.see("Include archived tasks")
	w.print()
	w.write("Tenant", "nobody")
	w.press("Show")
	w.gone("Buy some brushes")
	w.Press("l")
	w.see("Buy some brushes")
	w.Press("v")
	w.see("Hide the archive")
	for range 8 {
		w.Press("right")
	}
	w.see("Archived 0")
	w.print()
	w.Resize(style.Size{W: 230, H: 40})
	w.see("Triage")
	w.print()

	// Dragging a card to another lane moves the task there.
	screen := w.Screen()
	from, to := style.Point{}, style.Point{}
	for y := range screen.H {
		row := []rune(screen.Row(y))
		if x := strings.Index(string(row), "Buy some"); x >= 0 {
			from = style.Point{X: len([]rune(string(row)[:x])) + 2, Y: y}
		}
		if x := strings.Index(string(row), "Blocked"); x >= 0 && to == (style.Point{}) {
			to = style.Point{X: len([]rune(string(row)[:x])) + 2, Y: y + 6}
		}
	}
	w.Drag(from, to)
	w.see("waiting on a person")
	w.print()
}

func TestModel(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, func(asked kittest.Asked) kittest.Reply {
		talk := ""
		for _, m := range asked.Messages {
			said, _ := m["content"].(string)
			talk += said
		}
		role, _ := asked.Last()
		switch {
		case strings.Contains(talk, "\"fanout\""):
			return kittest.Reply{Text: `{"fanout": true, "rationale": "Two sides.", "tasks": [` +
				`{"title": "Paint the front", "body": "Front.", "assignee": "default", "parents": []},` +
				`{"title": "Paint the back", "body": "Back.", "assignee": "default", "parents": [0]}]}`}
		case strings.Contains(talk, "Triage column"):
			return kittest.Reply{Text: `{"title": "Paint the gate", "body": "**Goal**: A green gate."}`}
		case strings.Contains(talk, "Kanban task execution protocol") && role != "tool":
			return kittest.Reply{Tool: "kanban_complete", Args: `{"summary": "The door is green.", "result": "Painted."}`}
		}
		return kittest.Reply{Text: `{"est_tokens": 12000, "complexity": "M", "rationale": "This takes about a day."}`}
	})
	ctx := context.Background()
	off := false
	if _, err := (desk{env: env}).client().Orchestration(ctx, &kanbanv1.OrchestrationRequest{AutoDecompose: &off, AutoPromote: &off}); err != nil {
		t.Fatal(err)
	}
	gate := made(t, env, "The gate", func(r *kanbanv1.SaveRequest) { r.Triage = true })
	w := open(t, env, "show "+gate.GetId(), wide)
	w.see("Write up")
	w.Press("t")
	w.see("This takes about a day.")
	w.see("About 12,000")
	w.print()
	w.Press("esc")
	w.Press("p")
	w.see("is done.")
	w.print()
	w.press("Close")
	w.see("A green gate.")

	fence := made(t, env, "The fence", func(r *kanbanv1.SaveRequest) { r.Triage = true })
	env.Open("kanban", "show "+fence.GetId())
	w.see("Split")
	w.Press("s")
	w.see("Its new tasks")
	w.print()
	w.press("Close")
	w.see("Links 2")

	// A worker takes a task and leaves a log and a result.
	door := made(t, env, "Paint the door", func(r *kanbanv1.SaveRequest) { r.Assignee = "default" })
	env.Open("kanban", "workers")
	w.see("Start ready tasks")
	w.Press("s")
	w.see("Only show what would start")
	w.press("Start")
	w.see("started for default")
	w.print()
	w.press("Close")
	w.held("the worker to be done", func() bool { return read(t, env, door.GetId()).GetTask().GetStatus() == "done" })
	env.Open("kanban", "runs "+door.GetId())
	w.see("The door is green.")
	w.print()
	w.tab("Log")
	w.gone("Loading")
	w.print()
	env.Open("kanban", "run 1")
	w.see("Attempt 1")
	w.print()
}

func TestSession(t *testing.T) {
	env := kittest.Start(t, Views()...)
	fence := made(t, env, "Paint the fence", nil)
	created, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Create(context.Background(), &sessionsv1.CreateRequest{Directory: env.Folder})
	if err != nil {
		t.Fatal(err)
	}
	env.SetSession(kit.Session{ID: created.GetSession().GetId(), Profile: "default"})
	w := open(t, env, "subscriptions "+fence.GetId(), wide)
	w.see("Nobody is notified.")
	w.Press("a")
	w.see("Notify and wake the agent")
	w.Press("down")
	w.Press("enter")
	w.see("Session " + created.GetSession().GetId())
	w.print()
	w.Press("n")
	w.see("The chat's ID in the app")
	w.Press("esc")
	w.Press("d")
	w.see("Stop notifying Session")
	w.Press("y")
	w.see("Nobody is notified.")
}

func TestNoEnum(t *testing.T) {
	for _, key := range append(slices.Clone(laneKeys), outcomes...) {
		if strings.Contains(laneName(key), "_") || strings.Contains(first(outcome(key)), "_") {
			t.Errorf("%s has no words", key)
		}
	}
}
