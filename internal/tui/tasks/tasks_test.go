package tasks_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1/projectsv1connect"
	verifyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/verify/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/verify/v1/verifyv1connect"
	worktreesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1/worktreesv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/tasks"
)

func TestMain(m *testing.M) { harness.Main(m) }

// talk stands in for the Chat place: it says which conversation the window was sent to, or which line.
func talk() shell.Place {
	return shell.Place{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Console: true,
		View: func(v shell.Visit) element.Node { return component.Text("Conversation " + v.Session + v.Line) }}}}
}

// sizes are what every page is looked at in.
var sizes = map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}}

// start opens the window on the board. The server looks at the board every second.
func start(t *testing.T, o harness.Options, prepare ...func(conn link.Conn)) *harness.Rig {
	t.Helper()
	o.Places = []shell.Place{tasks.Place(), talk()}
	o.Prepare = func(_ string, conn link.Conn) {
		set(t, conn, "kanban_dispatch.interval", "1s")
		for _, fill := range prepare {
			fill(conn)
		}
	}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func set(t *testing.T, conn link.Conn, key, value string) {
	t.Helper()
	if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: key, Value: value, Consented: true}); err != nil {
		t.Fatal(err)
	}
}

func cards(conn link.Conn) kanbanv1connect.KanbanServiceClient {
	return kanbanv1connect.NewKanbanServiceClient(conn)
}

// off keeps the server from starting any card, so a test moves them alone.
func off(t *testing.T) func(link.Conn) {
	return func(conn link.Conn) { set(t, conn, "kanban_dispatch.enabled", "false") }
}

// add adds a card for the default profile and returns its ID.
func add(t *testing.T, conn link.Conn, title string) string {
	t.Helper()
	made, err := cards(conn).Save(background(t), &kanbanv1.SaveRequest{Title: &title, Assignee: "default"})
	if err != nil {
		t.Fatal(err)
	}
	return made.GetTask().GetId()
}

func move(t *testing.T, conn link.Conn, request *kanbanv1.MoveRequest) {
	t.Helper()
	if _, err := cards(conn).Move(background(t), request); err != nil {
		t.Fatal(err)
	}
}

func card(t *testing.T, conn link.Conn, id string) *kanbanv1.TaskResponse {
	t.Helper()
	got, err := cards(conn).Task(background(t), &kanbanv1.TaskRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// titled returns the card with a title, nil when the board has none.
func titled(t *testing.T, conn link.Conn, title string) *kanbanv1.Row {
	t.Helper()
	all, err := cards(conn).Tasks(background(t), &kanbanv1.TasksRequest{Archived: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range all.GetTasks() {
		if row.GetTitle() == title {
			return row
		}
	}
	return nil
}

// pick takes the row of the open menu that is the nth of what the server or the page offers.
func pick(r *harness.Rig, n int) {
	for range n {
		r.Keys("down")
	}
	r.Keys("enter")
}

// yes answers the question that is open. The answer that changes nothing has the keyboard first.
func yes(r *harness.Rig, title string) {
	r.T.Helper()
	r.See(title)
	r.Keys("left", "enter")
	r.Gone(title)
}

// closed waits until no form is open over the page. The server has the change a moment before the form is gone.
func closed(r *harness.Rig) {
	r.T.Helper()
	r.Until("the form to close", func() bool { return !r.Shows("Cancel") && !r.Shows("✕") })
}

// has fails the test unless the keyboard is on what says it is at.
func has(r *harness.Rig, at string) {
	r.T.Helper()
	r.Until("the keyboard on "+at, func() bool { return r.Focus() == at })
}

// A card that is written in the window is taken by a worker, which the window follows until the card is done.
func TestACardIsWorked(t *testing.T) {
	for name, o := range sizes {
		t.Run(name, func(t *testing.T) {
			model, hold := harness.NewModel(t), newHeld()
			model.On("Port the settings page", harness.Say{Text: "I look at the page first.", Tool: "kanban_heartbeat", Args: map[string]any{"note": "Reads the old page"}},
				harness.Say{Until: hold.until, Tool: "kanban_complete", Args: map[string]any{"summary": "The page is ported."}})
			r := start(t, o, func(conn link.Conn) { model.Connect(t, conn) })
			t.Cleanup(hold.release)
			r.See("No cards")
			r.Shot("board-empty-" + name)
			has(r, "button New card")
			r.Keys("enter")
			r.See("What has to be done")
			r.Type("Port the settings page")
			r.Shot("card-new-" + name)
			r.Keys("enter")
			r.Until("a worker on the card", func() bool { return titled(t, r.Conn, "Port the settings page").GetLive() })
			row := titled(t, r.Conn, "Port the settings page")
			if row.GetAssignee() != "default" {
				t.Fatalf("The card went to %q.", row.GetAssignee())
			}
			r.See("Works for")
			has(r, "listbox Running") // The person stays on the card as it moves on.
			r.Shot("board-running-" + name)
			r.Keys("enter")
			r.See("What its worker does")
			r.Shot("card-running-" + name)
			session := ""
			r.Until("the conversation of the worker", func() bool {
				for _, run := range card(t, r.Conn, row.GetId()).GetRuns() {
					session = run.GetSession()
				}
				return session != "" && r.Shows("Open its conversation")
			})
			r.Keys("o")
			r.See("Conversation " + session)
			r.Keys("esc")
			r.See("What its worker does")
			hold.release()
			r.Until("the card to be done", func() bool { return titled(t, r.Conn, "Port the settings page").GetStatus() == "done" })
			r.See("The page is ported.")
			r.Shot("card-done-" + name)
			r.Keys("esc")
			has(r, "listbox Done")
		})
	}
}

// held is something a model waits for until it is released, once.
type held struct {
	until chan struct{}
	done  bool
}

func newHeld() *held { return &held{until: make(chan struct{})} }

func (h *held) release() {
	if !h.done {
		h.done = true
		close(h.until)
	}
}

// A card nobody works on says why in the server's words, and one key gives such cards to a profile.
func TestAnUnassignedCardSaysWhy(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r := start(t, o)
			r.See("No cards")
			r.Keys("n")
			r.See("What has to be done")
			r.Type("Write the changelog")
			r.Keys("tab", "down", "up", "enter") // The field for the assignee opens on the present one, with nobody above it.
			r.TabTo("button", "Add the card")
			r.Keys("enter")
			r.Until("the card", func() bool { return titled(t, r.Conn, "Write the changelog") != nil })
			if row := titled(t, r.Conn, "Write the changelog"); row.GetAssignee() != "" || row.GetStatus() != "ready" {
				t.Fatalf("The card is %s with %q.", row.GetStatus(), row.GetAssignee())
			}
			all, err := cards(r.Conn).Tasks(background(t), &kanbanv1.TasksRequest{})
			if err != nil || len(all.GetWaits()) == 0 {
				t.Fatalf("The server says nothing about the card: %v", err)
			}
			first, _, _ := strings.Cut(all.GetWaits()[0], ".")
			r.See(first[:40])
			has(r, "listbox Ready")
			r.Shot("board-waits-" + name)
			r.Keys("enter")
			r.See(first[:40])
			r.Shot("card-waits-" + name)
			r.Keys("esc", "u")
			r.Until("the fallback profile", func() bool {
				got, err := cards(r.Conn).Orchestration(background(t), &kanbanv1.OrchestrationRequest{})
				return err == nil && got.GetDefaultAssignee() == "default"
			})
			r.Until("the assignee", func() bool { return titled(t, r.Conn, "Write the changelog").GetAssignee() == "default" })
		})
	}
}

// ways returns where a verb stands among the moves of a card.
func ways(t *testing.T, conn link.Conn, id, verb string) int {
	t.Helper()
	moves := card(t, conn, id).GetMoves()
	i := slices.IndexFunc(moves, func(m *kanbanv1.Move) bool { return m.GetVerb() == verb })
	if i < 0 {
		t.Fatalf("The card has no move %s.", verb)
	}
	return i
}

// take opens the moves of a card and takes one.
func take(r *harness.Rig, id, verb string) {
	r.T.Helper()
	closed(r)
	r.Keys("m")
	r.See("Move “")
	pick(r, ways(r.T, r.Conn, id, verb))
}

func TestACardGoesToEveryColumn(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			var id string
			r := start(t, o, off(t), func(conn link.Conn) { id = add(t, conn, "Ship the installer") })
			at := func() string { return card(t, r.Conn, id).GetTask().GetStatus() }
			has(r, "listbox Ready")

			// Scheduled, with its time. A time that has passed keeps the form open.
			take(r, id, "schedule")
			r.See("Wakes at")
			r.Type("2020-01-01 10:00")
			r.TabTo("button", "Schedule")
			r.Keys("enter")
			r.See("has passed already")
			r.TabTo("textbox", "Wakes at")
			r.Keys("ctrl+e", "ctrl+u")
			r.Type("tomorrow 9:30")
			r.See("It wakes on")
			r.Shot("move-schedule-" + name)
			r.TabTo("button", "Schedule")
			r.Keys("enter")
			r.Until("the card to be scheduled", func() bool { return at() == "scheduled" })
			want := time.Now().AddDate(0, 0, 1)
			if got := card(t, r.Conn, id).GetTask().GetUntil().AsTime().Local(); got.Day() != want.Day() || got.Hour() != 9 || got.Minute() != 30 {
				t.Fatalf("The card wakes at %v.", got)
			}
			has(r, "listbox Scheduled")

			// Back to Ready, and then blocked for an answer.
			take(r, id, "unblock")
			r.TabTo("button", "Unblock")
			r.Keys("enter")
			r.Until("the card to be ready", func() bool { return at() == "ready" })
			has(r, "listbox Ready")
			take(r, id, "block")
			r.See("What it waits for")
			r.Keys("down", "down", "enter", "tab")
			r.Type("Which mirror?")
			r.Shot("move-block-" + name)
			r.TabTo("button", "Block")
			r.Keys("enter")
			r.Until("the card to be blocked", func() bool { return at() == "blocked" })
			if kind := card(t, r.Conn, id).GetTask().GetBlockKind(); kind != "needs_input" {
				t.Fatalf("The card is blocked for %q.", kind)
			}
			r.See("Which mirror?")

			closed(r)

			// Done with a result, reached with the arrow that moves a card, and off the board.
			r.Keys("shift+right", "shift+right")
			for range 3 {
				if r.Shows("Resolution") {
					break
				}
				r.Keys("shift+right")
			}
			r.See("Resolution")
			r.Type("It is on both mirrors.")
			r.TabTo("textbox", "Result")
			r.Type("Version 3 is out.")
			r.TabTo("button", "Complete")
			r.Keys("enter")
			r.Until("the card to be done", func() bool { return at() == "done" })
			if got := card(t, r.Conn, id).GetTask().GetResult(); !strings.Contains(got, "Version 3 is out.") {
				t.Fatalf("The result is %q.", got)
			}
			has(r, "listbox Done")
			r.Keys("delete")
			yes(r, "Archive “Ship the installer”?")
			r.Until("the card to be archived", func() bool { return at() == "archived" })
			r.See("No cards")

			// The archive shows it, and it comes back from there.
			r.Keys("h")
			has(r, "listbox Archived")
			r.Shot("board-archive-" + name)
			r.Keys("m")
			r.See("Why")
			r.TabTo("button", "Reopen")
			r.Keys("enter")
			r.Until("the card to be back", func() bool { return at() == "ready" })
			take(r, id, "request-review")
			r.See("Reviewer")
			r.TabTo("button", "Request review")
			r.Keys("enter")
			r.Until("the card in review", func() bool { return at() == "review" })
		})
	}
}

func TestACommentAppears(t *testing.T) {
	for name, o := range sizes {
		t.Run(name, func(t *testing.T) {
			var id string
			r := start(t, o, off(t), func(conn link.Conn) { id = add(t, conn, "Fix the reconnect") })
			has(r, "listbox Ready")
			r.Keys("enter")
			r.See("About it")
			r.Keys("c")
			has(r, "textbox Comment")
			r.Type("It drops after \u202eten minutes.")
			r.Keys("enter")
			r.Until("the comment on the server", func() bool { return len(card(t, r.Conn, id).GetComments()) == 1 })
			r.See("ten minutes.")
			r.See(`\u202e`) // A hidden character shows as what it is.
			r.Shot("card-comment-" + name)

			// One by somebody else comes by itself.
			if _, err := cards(r.Conn).Comment(background(t), &kanbanv1.CommentRequest{Id: id, Text: "Only behind a proxy.", Author: "reviewer"}); err != nil {
				t.Fatal(err)
			}
			r.See("Only behind a proxy.")
		})
	}
}

func TestAQuestionIsAnsweredInPlace(t *testing.T) {
	for name, o := range sizes {
		t.Run(name, func(t *testing.T) {
			var id string
			r := start(t, o, off(t), func(conn link.Conn) {
				add(t, conn, "Something else")
				id = add(t, conn, "Set the retention")
				move(t, conn, &kanbanv1.MoveRequest{Id: id, Verb: "block", Kind: "needs_input", Reason: "Keep the logs for 30 or 90 days?"})
			})
			has(r, "listbox Blocked") // What waits for the person comes first.
			r.See("Keep the logs for 30")
			r.Shot("board-question-" + name)
			r.Keys("enter")
			has(r, "textbox Answer")
			r.Shot("card-question-" + name)
			r.Type("90 days, and say so in the docs.")
			r.Keys("enter")
			r.Until("the card to go on", func() bool { return card(t, r.Conn, id).GetTask().GetStatus() == "ready" })
			r.Until("the answer on the card", func() bool {
				return slices.ContainsFunc(card(t, r.Conn, id).GetComments(), func(c *kanbanv1.Comment) bool { return strings.Contains(c.GetBody(), "90 days, and say so") })
			})
			r.Gone("Answer it")
			r.See("90 days, and say so")
		})
	}
}

// Every column can be reached at 80 columns, and the names of the others stay on screen.
func TestEveryColumnIsReached(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small}, off(t), func(conn link.Conn) { add(t, conn, "A card") })
	has(r, "listbox Ready")
	for range 10 {
		r.Keys("left")
	}
	for _, name := range []string{"Triage", "Todo", "Scheduled", "Ready", "Running", "Blocked", "Review", "Done"} {
		has(r, "listbox "+name)
		for _, other := range []string{"Triage", "Todo", "Scheduled", "Ready 1", "Running", "Blocked", "Review", "Done"} {
			if !r.Shows(other) {
				t.Fatalf("On %s the screen does not name %s:\n%s", name, other, r.Text())
			}
		}
		r.Keys("right")
	}
}

// The rest of what is done to a card: it is edited, waits for another one, gets a file, and says where it works.
func TestACardIsKept(t *testing.T) {
	r := start(t, harness.Options{}, off(t), func(conn link.Conn) { add(t, conn, "Write the docs"); add(t, conn, "Name the option") })
	file := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(file, []byte("# The plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := titled(t, r.Conn, "Write the docs").GetId()
	has(r, "listbox Ready")
	r.Keys("/")
	r.Type("docs")
	r.Gone("Name the option")
	r.Keys("tab")
	r.TabTo("listbox", "Ready")
	r.Keys("enter")
	r.See("About it")
	r.Keys("e")
	r.See("Edit the card")
	r.Type(" and the guide")
	r.Keys("enter")
	r.Until("the new title", func() bool { return card(t, r.Conn, id).GetTask().GetTitle() == "Write the docs and the guide" })
	r.Gone("Edit the card")
	r.See("Write the docs and the guide")
	r.Keys("x")
	r.See("The worker's log")
	r.Shot("card-more")
	r.Keys("down", "enter")
	r.See("starts once the other card is done")
	r.Keys("tab", "enter")
	r.Until("the dependency", func() bool { return len(card(t, r.Conn, id).GetParents()) == 1 })
	r.See("Waits for “Name the option”")
	r.Keys("x")
	r.See("Stop waiting for Name the option")
	r.Keys("down", "down", "enter")
	r.Until("the dependency to go", func() bool { return len(card(t, r.Conn, id).GetParents()) == 0 })
	r.Keys("x")
	r.See("Attach a file")
	r.Keys("down", "down", "enter")
	r.See("File on this computer")
	r.Type(file)
	r.Keys("enter")
	r.Until("the file", func() bool { return len(card(t, r.Conn, id).GetAttachments()) == 1 })
	r.See("plan.md")
	saved := filepath.Join(filepath.Dir(file), "copy.md")
	save := func() {
		t.Helper()
		r.Keys("x")
		r.See("Save plan.md")
		pick(r, 3)
		r.See("A file that is there already is never replaced.")
		r.Keys("ctrl+e", "ctrl+u")
		r.Type(saved)
		r.Keys("enter")
	}
	save()
	r.Until("the saved file", func() bool { got, _ := os.ReadFile(saved); return string(got) == "# The plan\n" })
	r.Gone("A file that is there already is never replaced.")
	save()
	r.See("exists already.")
	r.Keys("esc")
	r.Gone("exists already.")
	r.Keys("x")
	r.See("Remove plan.md")
	pick(r, 4)
	yes(r, "Remove plan.md?")
	r.Until("the file to go", func() bool { return len(card(t, r.Conn, id).GetAttachments()) == 0 })
}

// more opens what is done to a card less often and takes the row with a title.
func more(r *harness.Rig, title string) {
	r.T.Helper()
	closed(r)
	r.Keys("x")
	r.See("The title, the details and the priority")
	all := []string{"Edit", "Wait for another card", "Attach a file", "Model", "Where it works", "What the worker is told", "The worker's log", "Tell a chat app", "Archive"}
	pick(r, slices.Index(all, title))
}

// What the next attempt of a card runs on, where it works, and what its worker is told.
func TestHowACardRuns(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			model, folder := harness.NewModel(t), t.TempDir()
			var id string
			r := start(t, o, off(t), func(conn link.Conn) { model.Connect(t, conn); id = add(t, conn, "Measure the start") })
			has(r, "listbox Ready")
			r.Keys("enter")
			r.See("About it")
			more(r, "Model")
			r.See("Reasoning effort")
			r.Shot("card-model-" + name)
			r.Keys("down", "down", "enter")
			r.TabTo("button", "Use it")
			r.Keys("enter")
			r.Until("the model", func() bool { return card(t, r.Conn, id).GetTask().GetModel() != "" })
			more(r, "Where it works")
			r.See("Workspace")
			r.Keys("down", "down", "down", "enter")
			r.See("Folder on the server's computer")
			r.Keys("tab")
			r.Type(folder)
			r.Shot("card-workspace-" + name)
			r.TabTo("button", "Work there")
			r.Keys("enter")
			r.Until("the folder", func() bool {
				row := card(t, r.Conn, id).GetTask()
				return row.GetWorkspaceKind() == "dir" && row.GetWorkspacePath() == folder
			})
			more(r, "What the worker is told")
			r.See("Measure the start")
			r.Until("the text", func() bool { return r.Shows(id) })
			r.Shot("card-context-" + name)
			r.Keys("esc")
			more(r, "The worker's log")
			r.See("No worker wrote anything")
			r.Keys("esc")
			more(r, "Tell a chat app")
			r.See("No chat app has a home chat yet.")
			r.Keys("esc")
			r.Gone("No chat app has a home chat yet.")
			r.Keys("esc")
			has(r, "listbox Ready")
			r.Keys("g")
			r.See("Say what would start")
			r.Keys("down", "enter")
			r.Gone("Say what would start")
		})
	}
}

// An idea waits in Triage until the planner wrote it up or split it.
func TestAnIdeaIsPlanned(t *testing.T) {
	model := harness.NewModel(t)
	helping(t, model, map[string]string{
		"You are the Kanban triage specifier": `{"title": "Add an offline mode", "body": "**Goal**: It works without a network."}`,
		"You are the Kanban decomposer": `{"fanout": true, "rationale": "Two parts.", "tasks": [{"title": "Draw the icon", "body": "In two sizes.", "assignee": "default", "parents": []},
			{"title": "Place the icon", "body": "In the header.", "assignee": "default", "parents": [0]}]}`})
	r := start(t, harness.Options{}, off(t), func(conn link.Conn) { model.Connect(t, conn) })
	r.See("No cards")
	for _, idea := range []string{"offline?", "a new icon"} {
		r.Until("no form", func() bool { return !r.Shows("Cancel") })
		r.Keys("n")
		r.See("What has to be done")
		r.Type(idea)
		r.TabTo("switch", "It is only an idea")
		r.Keys("space")
		r.TabTo("button", "Add the card")
		r.Keys("enter")
		r.Until("the idea in Triage", func() bool { return titled(t, r.Conn, idea).GetStatus() == "triage" })
		has(r, "listbox Triage")
		r.Until("the card on the board", func() bool { return !r.Shows("Cancel") && r.Shows(idea) })
		r.Keys("x")
		r.See("Split it")
		if idea == "offline?" {
			r.Shot("card-idea")
			pick(r, 1)
			r.Until("the card to be written up", func() bool { return titled(t, r.Conn, "Add an offline mode").GetStatus() == "ready" })
			continue
		}
		pick(r, 2)
		r.Until("the two cards", func() bool {
			return titled(t, r.Conn, "Draw the icon") != nil && titled(t, r.Conn, "Place the icon").GetParents() == 1
		})
	}
	r.See("Place the icon")
	r.Shot("board-planned")
}

// A worker is seen on the tab for workers and stopped from there.
func TestAWorkerIsStopped(t *testing.T) {
	model, hold := harness.NewModel(t), newHeld()
	model.On("Rewrite everything", harness.Say{Until: hold.until, Text: "I begin."})
	var id string
	r := start(t, harness.Options{}, func(conn link.Conn) { model.Connect(t, conn); id = add(t, conn, "Rewrite everything") })
	t.Cleanup(hold.release)
	r.Until("the worker", func() bool { return card(t, r.Conn, id).GetTask().GetLive() })
	r.Keys("2")
	r.See("works for")
	r.See("Its log")
	r.Shot("workers")
	set(t, r.Conn, "kanban_dispatch.enabled", "false") // So no other attempt starts after this one.
	r.Keys("s")
	yes(r, "Stop the worker of “Rewrite everything”?")
	r.Until("the card back in its queue", func() bool {
		got := card(t, r.Conn, id)
		return got.GetTask().GetStatus() == "ready" && got.GetRuns()[0].GetOutcome() == "reclaimed"
	})
	r.See("Nobody works right now")
	r.Keys("3")
	r.Until("the warnings", func() bool { return r.Shows("Nothing is wrong") || r.Shows("Open the card") })
	r.Shot("warnings")
}

// A board that is gone says so, and never looks like an empty one.
func TestABrokenBoardSaysSo(t *testing.T) {
	r := start(t, harness.Options{}, off(t), func(conn link.Conn) {
		name := "Old"
		if _, err := cards(conn).SaveBoard(background(t), &kanbanv1.SaveBoardRequest{Slug: "old", Create: true, Name: &name}); err != nil {
			t.Fatal(err)
		}
	})
	r.See("No cards")
	r.Keys("b")
	r.See("the one in use")
	r.Keys("down", "enter")
	r.Until("the other board", func() bool { return r.Shows("Old") && !r.Shows("the one in use") })
	if _, err := cards(r.Conn).RemoveBoard(background(t), &kanbanv1.RemoveBoardRequest{Slug: "old"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cards(r.Conn).RemoveBoard(background(t), &kanbanv1.RemoveBoardRequest{Slug: "old", Delete: true}); err != nil {
		t.Fatal(err)
	}
	r.See("out of date")
	r.Shot("board-broken")
}

func TestBoards(t *testing.T) {
	r := start(t, harness.Options{}, off(t))
	r.See("No cards")
	r.Keys("4")
	r.See("In commands")
	r.Keys("n")
	r.See("What it is for")
	r.Type("Release 3")
	r.Keys("enter")
	boards := func() []*kanbanv1.Board {
		all, err := cards(r.Conn).Boards(background(t), &kanbanv1.BoardsRequest{Archived: true})
		if err != nil {
			t.Fatal(err)
		}
		return all.GetBoards()
	}
	r.Until("the board", func() bool {
		return slices.ContainsFunc(boards(), func(b *kanbanv1.Board) bool { return b.GetSlug() == "release-3" && b.GetName() == "Release 3" })
	})
	closed(r)
	has(r, "listbox Boards")
	r.See("Release 3")
	r.Shot("boards")
	r.Keys("down")
	r.Keys("u")
	r.Until("the board in use", func() bool {
		return slices.ContainsFunc(boards(), func(b *kanbanv1.Board) bool { return b.GetSlug() == "release-3" && b.GetCurrent() })
	})
	r.Keys("delete")
	yes(r, "Archive the board Release 3?")
	r.Until("the board to be archived", func() bool {
		return slices.ContainsFunc(boards(), func(b *kanbanv1.Board) bool { return b.GetSlug() == "release-3" && b.GetArchived() })
	})
}

// project makes a folder whose own recipe builds and tests with the commands given.
func project(t *testing.T, build, test string) string {
	t.Helper()
	folder := t.TempDir()
	if err := os.MkdirAll(filepath.Join(folder, ".icebath"), 0o700); err != nil {
		t.Fatal(err)
	}
	recipe(t, folder, build, test)
	// The server keeps results only for what it takes for a project.
	if err := os.WriteFile(filepath.Join(folder, "go.mod"), []byte("module example.com/slow\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return folder
}

func recipe(t *testing.T, folder, build, test string) {
	t.Helper()
	text := `{"version": 1, "recipe": {"name": "A slow project", "kind": "custom", "bootstrap": [], "build": ["` + build + `"], "test": ["` + test + `"], "start": null, "port": null, "readinessPath": "/", "evidence": []}}`
	if err := os.WriteFile(filepath.Join(folder, ".icebath", "environment.json"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func projects(conn link.Conn) projectsv1connect.ProjectServiceClient {
	return projectsv1connect.NewProjectServiceClient(conn)
}

// A run that takes longer than two minutes is followed to its end, and another one is stopped.
func TestBuildAndTestToTheEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("The run takes more than two minutes.")
	}
	folder := project(t, "sleep 125", "true")
	r := start(t, harness.Options{}, func(conn link.Conn) { set(t, conn, "tools.verify.on_stop", "on") }) // The server keeps results only then.
	r.Go("Projects")
	r.See("No projects")
	r.Shot("projects-empty")
	r.Keys("enter")
	r.See("Folder on the server's computer")
	r.Type("The slow one")
	r.Keys("tab")
	r.Type(folder)
	r.Shot("project-new")
	r.Keys("enter")
	r.Until("the project", func() bool {
		all, err := projects(r.Conn).List(background(t), &projectsv1.ListRequest{})
		return err == nil && len(all.GetProjects()) == 1
	})
	r.See("sleep 125")
	began := time.Now()
	r.Keys("t")
	r.See("runs")
	r.Shot("check-running")
	for time.Since(began) < 5*time.Minute && !r.Shows("Everything passed.") {
		r.Advance(time.Second)
		time.Sleep(200 * time.Millisecond)
	}
	r.See("Everything passed.")
	if took := time.Since(began); took < 2*time.Minute {
		t.Fatalf("The run took %v, which proves nothing about a long one.", took)
	}
	r.Shot("check-passed")
	got, err := verifyv1connect.NewVerifyServiceClient(r.Conn).Status(background(t), &verifyv1.StatusRequest{Cwd: folder})
	if err != nil || got.GetStatus() != "passed" {
		t.Fatalf("The server says %v, %v.", got, err)
	}
	r.Keys("t")
	r.See("Stop the run")
	r.See("runs")
	r.Keys("s")
	r.See("You stopped it")
	r.Shot("check-stopped")
}

// A failing command says so, with what it wrote.
func TestAFailingCheckSaysSo(t *testing.T) {
	for name, o := range map[string]harness.Options{"small": {Size: harness.Small}, "light": {Light: true}} {
		t.Run(name, func(t *testing.T) {
			folder := project(t, "echo Compiled", "ls /nowhere-at-all")
			r := start(t, o, func(conn link.Conn) {
				if _, err := projects(conn).Create(background(t), &projectsv1.CreateRequest{Name: "Broken", Folders: []string{folder}, Use: true}); err != nil {
					t.Fatal(err)
				}
			})
			r.Go("Projects")
			r.See("Broken")
			r.Shot("projects-" + name)
			if name == "small" {
				r.Keys("enter")
			}
			r.See("ls /nowhere-at-all")
			r.Keys("t")
			r.See("failed with exit code")
			r.Gone("Stop the run")
			r.Shot("check-failed-" + name)
		})
	}
}

func git(t *testing.T, folder string, args ...string) {
	t.Helper()
	run := exec.Command("git", append([]string{"-C", folder, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// repository makes a git repository with one commit in a folder of the test.
func repository(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("Hello.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-m", "Start")
	return repo
}

func TestAWorktreeIsMadeAndSettled(t *testing.T) {
	for name, o := range sizes {
		t.Run(name, func(t *testing.T) {
			repo := repository(t)
			r := start(t, o)
			trees := func() *worktreesv1.AuditResponse {
				got, err := worktreesv1connect.NewWorktreeServiceClient(r.Conn).Audit(background(t), &worktreesv1.AuditRequest{Directory: repo})
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			r.Go("Worktrees")
			r.See("Which repository?")
			r.Keys("enter")
			r.See("Folder on the server's computer")
			r.Type(repo)
			r.Keys("enter")
			r.See("No worktrees")
			for _, tree := range []string{"clean", "busy"} {
				r.Keys("n")
				r.See("Its folder and its branch are named after it.")
				r.Type(tree)
				if tree == "clean" {
					r.Shot("worktree-new-" + name)
				}
				r.Keys("enter")
				r.Until("the worktree "+tree, func() bool {
					return slices.ContainsFunc(trees().GetTrees(), func(w *worktreesv1.TreeRecord) bool { return w.GetName() == tree })
				})
				r.Gone("Its folder and its branch are named after it.")
			}
			folder := ""
			for _, w := range trees().GetTrees() {
				if w.GetName() == "busy" {
					folder = w.GetPath()
				}
			}
			if err := os.WriteFile(filepath.Join(folder, "draft.md"), []byte("Not finished.\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			r.Shot("worktrees-" + name)
			settle := func(tree string, down int) {
				t.Helper()
				r.Keys("/", "ctrl+e", "ctrl+u")
				r.Type(tree)
				r.Keys("enter")
				if name == "small" {
					r.Until("the list", func() bool { return r.Focus() == "listbox Worktrees" })
					r.Keys("enter")
					r.See("Settle it")
				}
				r.TabTo("button", "Settle it")
				r.Keys("enter")
				r.See("By the server's rule")
				if down > 0 {
					r.Shot("worktree-settle-" + name)
				}
				for range down {
					r.Keys("down")
				}
				r.TabTo("button", "Settle it")
				r.Keys("enter")
				r.Gone("By the server's rule")
			}
			settle("busy", 2) // Archived, since it holds work.
			r.Until("the archive", func() bool { return len(trees().GetArchives()) == 1 && len(trees().GetTrees()) == 1 })
			if _, err := os.Stat(folder); !os.IsNotExist(err) {
				t.Fatalf("The archived worktree is still there: %v", err)
			}
			settle("clean", 0)
			r.Until("the clean one to go", func() bool { return len(trees().GetTrees()) == 0 })
			r.Keys("2")
			r.See("busy")
			if name == "small" {
				r.TabTo("listbox", "Archives")
				r.Keys("enter")
			}
			r.TabTo("button", "Bring it back")
			r.Keys("enter")
			r.See("Empty puts it where it was.")
			r.Keys("enter")
			r.Until("the draft to be back", func() bool { _, err := os.Stat(filepath.Join(folder, "draft.md")); return err == nil })
		})
	}
}

// helping has the model answer the questions a feature of the server asks it beside a conversation: each key is what such a question holds,
// with the answer to it. The harness's model answers only conversations.
func helping(t *testing.T, model *harness.Model, answers map[string]string) {
	t.Helper()
	to, err := url.Parse(strings.TrimSuffix(model.URL, "/v1"))
	if err != nil {
		t.Fatal(err)
	}
	pass := httputil.NewSingleHostReverseProxy(to)
	pass.FlushInterval = -1
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		for asked, answer := range answers {
			if strings.Contains(string(body), asked) {
				said, _ := json.Marshal(answer)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"id":"x","object":"chat.completion","model":"model-a","choices":[{"index":0,"message":{"role":"assistant","content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`, said)
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		pass.ServeHTTP(w, r)
	}))
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	model.URL = server.URL + "/v1"
}

// The worktrees of a conversation are settled together, and a cleanup says what it would do before it does it.
func TestTheWorktreesOfAConversation(t *testing.T) {
	repo := repository(t)
	r := start(t, harness.Options{})
	own := r.Link.Client().Conn()
	made, err := sessionsv1connect.NewSessionServiceClient(own).Create(background(t), &sessionsv1.CreateRequest{Directory: repo, Title: "Tree work"})
	if err != nil {
		t.Fatal(err)
	}
	id := made.GetSession().GetId()
	owned := func() []*worktreesv1.OwnedTree {
		got, err := worktreesv1connect.NewWorktreeServiceClient(r.Conn).Owned(background(t), &worktreesv1.OwnedRequest{SessionId: id})
		if err != nil {
			t.Fatal(err)
		}
		return got.GetTrees()
	}
	r.Go("Worktrees")
	r.Keys("r")
	r.See("Folder on the server's computer")
	r.Type(repo)
	r.Keys("enter")
	r.See("No worktrees")
	r.Keys("n")
	r.See("Conversation that works in it")
	r.Type("mine")
	r.Keys("tab", "down")
	r.See("Tree work")
	r.Keys("down", "enter")
	r.TabTo("button", "Make it")
	r.Keys("enter")
	r.Until("the worktree of the conversation", func() bool { return len(owned()) == 1 && owned()[0].GetPresent() })
	r.Gone("Conversation that works in it")
	r.Keys("p")
	r.See("First you see what would go.")
	r.Shot("cleanup")
	r.TabTo("button", "Show what would go")
	r.Keys("enter")
	r.Until("the plan", func() bool { return r.Shows("Nothing would go.") || r.Shows("Clean up now") })
	r.Shot("cleanup-plan")
	r.Keys("esc")
	r.Gone("Nothing would go.")
	r.Keys("3")
	r.See("Settle all of them")
	r.Shot("worktrees-talk")
	r.Keys("s")
	r.See("What becomes of it")
	r.Keys("down", "down", "down") // Discard, which asks first.
	r.TabTo("button", "Settle them")
	r.Keys("enter")
	yes(r, "Discard every worktree of this conversation?")
	r.Until("the worktree to go", func() bool { return len(owned()) == 1 && !owned()[0].GetPresent() })
	r.See("Make it again")
	r.TabTo("button", "Make it again")
	r.Keys("enter")
	r.Until("the worktree again", func() bool { return owned()[0].GetPresent() })
}

func TestAGateIsPassed(t *testing.T) {
	for name, o := range sizes {
		t.Run(name, func(t *testing.T) {
			model, hold := harness.NewModel(t), newHeld()
			helping(t, model, map[string]string{"Reply ONLY with a single JSON object": `{"verdict": "done", "reason": "The parser is there."}`})
			model.On("Ship the parser", harness.Say{Until: hold.until, Text: "The parser is done."})
			var id string
			r := start(t, o, func(conn link.Conn) { model.Connect(t, conn) })
			own := r.Link.Client().Conn() // The conversation is the window's, since only the window that holds one gives it a goal.
			made, err := sessionsv1connect.NewSessionServiceClient(own).Create(background(t), &sessionsv1.CreateRequest{Directory: t.TempDir(), Title: "Parser work"})
			if err != nil {
				t.Fatal(err)
			}
			id = made.GetSession().GetId()
			model.On("Say hello", harness.Say{Text: "Hello."})
			if _, err := agentv1connect.NewAgentServiceClient(own).Send(background(t), &agentv1.SendRequest{SessionId: id, Text: "Say hello"}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(hold.release)
			goal := func() *agentv1.Goal {
				got, err := agentv1connect.NewAgentServiceClient(r.Conn).Goals(background(t), &agentv1.GoalsRequest{All: true})
				if err != nil {
					t.Fatal(err)
				}
				for _, g := range got.GetGoals() {
					if g.GetSessionId() == id {
						return g
					}
				}
				return nil
			}
			r.Go("Goals")
			r.See("No goals")
			r.Shot("goals-empty-" + name)
			r.Keys("enter")
			r.See("What has to be reached")
			r.Until("the conversation to choose", func() bool { r.Keys("down"); return r.Shows("Parser work") })
			r.Keys("enter", "tab")
			r.Type("Ship the parser")
			r.Shot("goal-new-" + name)
			r.Keys("ctrl+enter")
			r.Until("the goal", func() bool { return goal().GetText() == "Ship the parser" })
			r.Gone("What has to be reached")
			if name == "small" {
				r.TabTo("listbox", "Goals")
				r.Keys("enter")
			}
			r.See("Add a gate")
			r.Keys("t")
			r.See("The command runs in the folder")
			r.Type("true")
			r.Keys("enter")
			r.Until("the gate", func() bool { return len(goal().GetGates()) == 1 })
			r.Gone("The command runs in the folder")
			r.Keys("s")
			r.See("is true as well")
			r.Type("The README names it")
			r.Keys("enter")
			r.Until("the sub-goal", func() bool { return len(goal().GetSubgoals()) == 1 })
			r.Gone("is true as well")
			r.See("It has not run yet.")
			r.Shot("goal-" + name)
			r.Keys("h") // A goal that is reached leaves the list of those that go on.
			hold.release()
			r.Until("the gate to pass", func() bool {
				g := goal().GetGates()
				return len(g) == 1 && g[0].ExitCode != nil && g[0].GetExitCode() == 0
			})
			r.See("It passed.")
			r.Shot("goal-gate-passed-" + name)
			r.Until("the goal to be reached", func() bool { return goal().GetStatus() == "done" })
			r.TabTo("button", "Open its conversation")
			r.Keys("enter")
			r.See("Conversation " + id)
		})
	}
}

// Each page's settings are the server's own sections, on a tab of the page.
func TestSettings(t *testing.T) {
	r := start(t, harness.Options{}, off(t))
	for _, page := range []struct{ title, tab, shows string }{{"Board", "5", "Follow new tasks"}, {"Projects", "2", "Reminders"}, {"Worktrees", "4", "Own worktree"}, {"Goals", "2", "Goal checks"}} {
		r.Go(page.title)
		r.Keys(page.tab)
		r.Gone("Loading")
		r.See(page.shows)
		r.Shot("settings-" + strings.ToLower(page.title))
	}
}
