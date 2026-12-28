package storage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the open pages the same way the program does: the last page is visible and the pages below it are hidden.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	all := make([]element.Node, len(open))
	for i, p := range open {
		all[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return component.Col(component.Props{Style: kit.Fill}, all...)
})

// window is a client with an open view.
type window struct {
	*utility.Harness
	t      *testing.T
	env    *kit.Env
	opened []string // Sessions that the views opened in the chat
}

var (
	wide   = style.Size{W: 120, H: 40}
	narrow = style.Size{W: 80, H: 24}
)

// start starts a new server with a separate home folder and returns a client for it.
func start(t *testing.T) (env *kit.Env, home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME", "HF_TOKEN", "HUGGING_FACE_HUB_TOKEN", "HTTP_PROXY", "HTTPS_PROXY",
		"http_proxy", "https_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(name, "")
	}
	return kittest.Start(t, Views()...), home
}

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) *window {
	t.Helper()
	w := &window{t: t, env: env}
	env.Bind(kit.Hooks{OpenSession: func(id, _ string) { w.opened = append(w.opened, id) }})
	env.Open(view, arg)
	w.Harness = kittest.Mount(t, env, pages(), size)
	return w
}

// turn opens another view in the same window.
func (w *window) turn(view, arg string) {
	w.t.Helper()
	w.Act(func() { w.env.Open(view, arg) })
}

// back closes the top page.
func (w *window) back() {
	w.t.Helper()
	w.Act(func() { w.env.Back() })
}

// see waits until a text is on the screen and advances the view's clock while it waits.
func (w *window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is off the screen.
func (w *window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w *window) until(want string, shown bool) {
	w.t.Helper()
	for range 600 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// print logs the screen.
func (w *window) print(what string) {
	w.t.Helper()
	w.t.Log(what + "\n" + w.Screen().String())
}

// last waits for an element with a role and a label and returns the last match. When a dialog is open, that is the dialog's element.
func (w *window) last(role, label string) *element.Host {
	w.t.Helper()
	for range 600 {
		if found := w.Find(utility.Query{Role: role, Label: label}); len(found) > 0 {
			host := found[len(found)-1]
			w.Act(func() { host.ScrollIntoView(style.AlignAuto) })
			return host
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("there is no %s %q\n%s", role, label, w.Screen().String())
	return nil
}

// press clicks a button. It waits for the toasts to disappear first because they could cover the button.
func (w *window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.last("button", label))
}

// tab opens a tab by its label.
func (w *window) tab(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write replaces the text in the field with a label.
func (w *window) write(label, text string) {
	w.t.Helper()
	w.Click(w.last("textbox", label))
	w.Press("end")
	w.Press("shift+home")
	w.Press("backspace")
	w.Type(text)
}

// flip toggles a switch.
func (w *window) flip(label string) {
	w.t.Helper()
	w.Click(w.last("switch", label))
}

// finish waits until a task ends and closes its log.
func (w *window) finish(what string) {
	w.t.Helper()
	w.see("Done in")
	w.print(what)
	w.press("Close")
	w.gone("Done in")
}

// talk imports a session last used the given number of days ago, with a prompt and a reply for each of asks.
func talk(t *testing.T, env *kit.Env, id, title string, days int, asks ...string) {
	t.Helper()
	at := time.Now().Add(-time.Duration(days)*24*time.Hour - time.Hour)
	var all []*sessionsv1.Message
	for i, ask := range asks {
		all = append(all,
			&sessionsv1.Message{Role: sessionsv1.Role_ROLE_USER, Text: ask, Time: timestamppb.New(at.Add(time.Duration(2*i) * time.Minute))},
			&sessionsv1.Message{
				Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "Answer to: " + ask, FinishReason: "stop",
				Time: timestamppb.New(at.Add(time.Duration(2*i+1) * time.Minute)),
			})
	}
	_, err := stored(env).Import(context.Background(), &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{
		Session: &sessionsv1.Session{Id: id, Title: title, Source: "tui", Model: "model-a", Created: timestamppb.New(at), Updated: timestamppb.New(at),
			Ended: timestamppb.New(at.Add(time.Hour)), EndReason: "new_session"},
		Messages: all,
	}}})
	if err != nil {
		t.Fatal(err)
	}
}

// ids returns the profile's session IDs.
func ids(t *testing.T, env *kit.Env, archived bool) []string {
	t.Helper()
	listed, err := stored(env).List(context.Background(), &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{IncludeArchived: archived, IncludeEmpty: true}})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range listed.GetSessions() {
		out = append(out, s.GetId())
	}
	slices.Sort(out)
	return out
}

const (
	garden = "20260101_100000_aaaaaa"
	bread  = "20260101_110000_bbbbbb"
)

func TestStorage(t *testing.T) {
	env, _ := start(t)
	talk(t, env, garden, "Garden plans", 200, "Which roses last?", "And which smell?")
	talk(t, env, bread, "Bread", 2, "How long does the dough rest?")
	w := open(t, env, "storage", "", wide)
	w.see("The store can be read and is healthy")
	w.see("Session sources")
	w.print("The overview")
	w.Resize(narrow)
	w.print("The overview in a small window")
	w.Resize(wide)
	w.Press("c")
	w.finish("The check")

	w.tab("Upkeep")
	w.see("Compact the store")
	w.print("Upkeep")
	w.Resize(narrow)
	w.print("Upkeep in a small window")
	w.Resize(wide)
	w.Press("down")
	w.Press("g")
	w.finish("Compacting")
	w.Press("down")
	w.Press("l")
	w.finish("A rebuild preview")
	w.Press("enter")
	w.see("Preview only")
	w.print("The rebuild options")
	w.press("Run")
	w.finish("A rebuild that changes nothing")
	for _, task := range []string{"sweep", "empty", "retitle", "orphans", "markers"} {
		w.turn("storage", "stats")
		w.see("The store can be read")
		w.Act(func() { runUpkeep(env, "", taskNamed(task), taskNamed(task).look, nil) })
		w.finish("Preview: " + task)
	}
	w.turn("storage", "journal")
	w.see("Change the store's journal")
	w.Press("o")
	w.see("Database file")
	w.press("Run")
	w.finish("The journal")

	w.tab("System prompts")
	w.see("All sessions in the profile were checked")
	w.print("System prompts")
	w.Press("b")
	w.press("Yes")
	w.see("No system prompt was saved")
	w.Press("s")
	w.see("Garden plans")
	w.print("Choosing a session")
	w.Press("tab")
	w.Type("Garden")
	w.gone("Bread")
	// The first Enter moves from the search field to the list, and the second picks the option.
	w.Press("down")
	w.Press("enter")
	w.Press("enter")
	w.see("has no saved system prompt")

	w.tab("Interrupted")
	w.see("Nothing was interrupted in the newest 2 sessions")
	w.print("Interrupted messages")
	w.turn("storage", "discard "+garden)
	w.see("has no interrupted message")
}

// change edits the store without the server, to create states that only a crash or a chat app leaves behind.
func change(t *testing.T, env *kit.Env, statement string, args ...any) {
	t.Helper()
	stats, err := stored(env).Stats(context.Background(), &sessionsv1.StatsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	// The server in this process registers the driver.
	db, err := sql.Open("sqlite", stats.GetPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	done, err := db.Exec(statement, args...)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := done.RowsAffected(); err != nil || n == 0 {
		t.Fatalf("the change affected %d rows: %v", n, err)
	}
}

func TestInterrupted(t *testing.T) {
	env, _ := start(t)
	kittest.Model(t, env, nil)
	id := reply(t, env)
	change(t, env, `UPDATE admissions SET status = 'unknown', outcome = NULL, settled_at = NULL WHERE session_id = ?`, id)
	w := open(t, env, "storage", "lost", wide)
	w.see("Say hello.")
	w.print("An interrupted message")
	w.Press("d")
	w.see("The agent will not answer it")
	w.press("Yes")
	w.see("Nothing was interrupted in the 1 session")
}

func TestExport(t *testing.T) {
	env, home := start(t)
	talk(t, env, garden, "Garden plans", 200, "Which roses last?", "And which smell?")
	talk(t, env, bread, "Bread", 2, "How long does the dough rest?")
	w := open(t, env, "storage", "export", wide)
	w.see("Every session in the profile is exported")
	w.print("The export form")
	w.Resize(narrow)
	w.print("The export form in a small window")
	w.Resize(wide)

	// The preview lists the sessions, and the export saves the files on this computer.
	w.press("Preview")
	w.see("2 sessions. Nothing was changed")
	w.print("The export preview")
	w.back()
	w.see("Folder on this computer")
	w.write("Folder on this computer", filepath.Join(home, "out"))
	w.press("Export")
	w.finish("An export to this computer")
	files, _ := filepath.Glob(filepath.Join(home, "out", "*.md"))
	if len(files) != 2 {
		t.Fatalf("the export created the files %v", files)
	}

	// The slash command's options export a single session to a file on the server's computer.
	w.turn("storage", `export "Garden plans" --format jsonl --output `+filepath.Join(home, "garden.jsonl"))
	w.see("Garden plans")
	w.print("An export with options")
	w.press("Export")
	w.finish("An export on the server's computer")
	backup, err := os.ReadFile(filepath.Join(home, "garden.jsonl"))
	if err != nil || !strings.Contains(string(backup), "Which roses last?") {
		t.Fatalf("the backup is %q: %v", backup, err)
	}

	// Export with a filter.
	w.turn("storage", "export --title bread")
	w.see("with \"bread\" in the title")
	w.press("Set the conditions")
	w.see("Use the filter")
	w.print("The export conditions")
	w.press("Cancel")
	w.press("Preview")
	w.see("1 session. Nothing was changed")
	w.back()

	// An upload asks for the destination's required fields.
	w.turn("storage", "export "+garden+" --format trace --upload huggingface")
	w.see("Write token")
	w.print("An upload")
	w.press("Export")
	w.see("Fill in \"Write token\" first.")

	// Save full transcripts on this computer and import them again as new sessions.
	w.turn("storage", "export "+garden)
	w.see("View full transcripts")
	w.press("View full transcripts")
	w.see("Whole conversations")
	w.press("View")
	w.see("Everything the server has about these sessions")
	w.print("Full transcripts")
	w.Press("enter")
	w.see("And which smell?")
	w.print("A transcript")
	w.back()
	w.see("Save all to this computer")
	w.Press("s")
	w.see("File on this computer")
	w.write("File on this computer", filepath.Join(env.Folder, "garden.json"))
	w.press("Save")
	w.see("Saved")
	w.turn("storage", "import")
	w.see("Claude Code")
	w.press("Import transcripts")
	w.see("garden.json")
	w.Type("garden")
	w.Press("enter")
	w.press("Choose")
	w.see("1 session is ready to be imported")
	w.flip("Create new sessions")
	w.print("Transcripts to import")
	w.press("Import")
	w.see("Imported")
	w.print("The import result")
	if got := ids(t, env, true); len(got) != 3 {
		t.Fatalf("the sessions are %v", got)
	}
}

func TestImport(t *testing.T) {
	env, home := start(t)
	folder := filepath.Join(home, ".claude", "projects", "yard")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	var talk strings.Builder
	for i, text := range []string{"Paint the fence", "The fence is green.", "Thank you", "You are welcome."} {
		role := []string{"user", "assistant"}[i%2]
		talk.WriteString(`{"type":"` + role + `","sessionId":"s1","cwd":"/yard","timestamp":"2026-05-0` + string(rune('1'+i)) + `T10:00:00Z","message":{"role":"` + role +
			`","content":"` + text + `"}}` + "\n")
	}
	if err := os.WriteFile(filepath.Join(folder, "s1.jsonl"), []byte(talk.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(home, "notes.jsonl")
	if err := os.WriteFile(other, []byte(talk.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "storage", "import", wide)
	w.see("Claude Code")
	w.print("The ways to import")
	w.Resize(narrow)
	w.print("The ways to import in a small window")
	w.Resize(wide)

	// The test previews a conversation from an agent's list, then imports it.
	w.turn("storage", "import claude")
	w.see("Paint the fence")
	w.print("An agent's conversations")
	w.Press("v")
	w.see("The fence is green.")
	w.print("A conversation before the import")
	w.Press("i")
	w.see("Its session ID is")
	w.press("Stay here")
	w.see("Imported as")

	// The server cannot tell which agent wrote a file outside the agents' folders, so it asks.
	w.turn("storage", "import")
	w.see("Import another agent's file")
	w.press("Import another agent's file")
	w.write("File on the server's computer", other)
	w.Press("enter")
	w.see("cannot tell which agent")
	w.print("Which agent")
	w.Press("enter")
	w.see("Messages 1 to 4 of 4")

	// Restore exports from this computer, whole and in parts, and from the server's computer.
	exported := filepath.Join(env.Folder, "all.jsonl")
	err := streamSave(context.Background(), env, &sessionsv1.SaveRequest{Format: "jsonl", Output: exported}, func(*sessionsv1.SaveResponse) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, way := range []string{"Restore an export", "Restore in parts"} {
		had := ids(t, env, true)
		for _, id := range had {
			if _, err := stored(env).Delete(context.Background(), &sessionsv1.DeleteRequest{Id: id}); err != nil {
				t.Fatal(err)
			}
		}
		w.turn("storage", "import")
		w.see("Claude Code")
		w.press(way)
		w.see("all.jsonl")
		w.Type("all")
		w.Press("enter")
		w.press("Choose")
		w.finish(way)
		if got := ids(t, env, true); !slices.Equal(got, had) {
			t.Fatalf("%s left the sessions %v instead of %v", way, got, had)
		}
	}
	// The server keeps an export after a failed restore.
	broken := filepath.Join(env.Folder, "broken.jsonl")
	if err := os.WriteFile(broken, []byte("This is not an export.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.press("Restore an export")
	w.see("broken.jsonl")
	w.Press("end")
	w.Press("enter")
	w.press("Choose")
	w.see("Failed after")
	w.print("A broken export")
	w.press("Close")
	w.press("Restore broken.jsonl again")
	w.see("Failed after")
	w.press("Close")

	w.turn("storage", "restore "+exported)
	w.see("File on the server's computer")
	w.press("Restore")
	w.finish("A file on the server's computer")
}

func TestPruning(t *testing.T) {
	env, _ := start(t)
	talk(t, env, garden, "Garden plans", 200, "Which roses last?")
	talk(t, env, bread, "Bread", 100, "How long does the dough rest?")
	talk(t, env, "20260101_120000_cccccc", "Fence", 20, "Which color?")
	empty, err := stored(env).Create(context.Background(), &sessionsv1.CreateRequest{Title: "Quiet chat", Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	// A chat app opened the session, but nobody wrote anything.
	change(t, env, `UPDATE sessions SET title = NULL, last_activity_at = NULL, source = 'telegram', session_key = 'telegram:1', chat_id = '1', chat_type = 'dm' WHERE id = ?`,
		empty.GetSession().GetId())
	w := open(t, env, "autoprune", "", wide)
	w.see("The server keeps old sessions")
	w.see("2 sessions are old enough")
	w.print("Cleanup at startup")
	w.Resize(narrow)
	w.print("Cleanup at startup in a small window")
	w.Resize(wide)
	w.Press("c")
	w.see("Delete sessions that were not used")
	w.press("Yes")
	w.see("The server deletes sessions that were not used")
	w.Press("down")
	w.Press("e")
	w.see("Save")
	w.print("Changing the retention")
	w.Press("shift+home")
	w.Type("150")
	w.press("Save")
	w.see("1 session is old enough")
	w.Press("u")
	w.see("2 sessions are old enough")
	w.turn("autoprune", "later")
	w.see("Wait one week")
	w.press("Yes")
	w.gone("Wait one week")

	// Deleting previews the sessions and keeps the sessions that are left out.
	w.tab("Delete")
	w.see("2 sessions are chosen")
	w.print("Sessions to delete")
	w.Resize(narrow)
	w.print("Sessions to delete in a small window")
	w.Resize(wide)
	w.Press("x")
	w.see("1 session is chosen")
	w.Press("d")
	w.see("This cannot be undone")
	w.print("The question")
	w.press("Yes")
	w.see("1 session was deleted")
	if got := ids(t, env, true); len(got) != 3 {
		t.Fatalf("the sessions are %v", got)
	}
	w.press("Every ended session")
	w.see("Every ended session in the profile")
	w.print("Every session")

	// Archiving needs another condition in addition to the idle time.
	w.tab("Archive")
	w.see("Set the conditions")
	w.print("An archive without a condition")
	w.Press("f")
	w.see("Use the filter")
	w.write("Title", "fence")
	w.see("The filter:")
	w.print("The conditions")
	w.press("Use the filter")
	w.see("1 session is chosen")
	w.Press("d")
	w.press("Yes")
	w.see("1 session was archived")
	if got := ids(t, env, false); slices.Contains(got, "20260101_120000_cccccc") {
		t.Fatalf("the archived session is still listed among %v", got)
	}

	w.tab("Never used")
	w.see("There are no unused sessions")
	w.Press("a")
	w.write("Days", "0")
	w.press("OK")
	w.see("Any age")
	w.see("Untitled session")
	w.print("Unused sessions")
	w.Press("d")
	w.press("Yes")
	w.see("1 session was deleted")

	w.turn("storage", "delete --title nothing")
	w.see("No session matches")
}

func TestInsights(t *testing.T) {
	env, _ := start(t)
	kittest.Model(t, env, nil)
	talk(t, env, garden, "Garden plans", 5, "Which roses last?", "And which smell?")
	talk(t, env, bread, "Bread", 1, "How long does the dough rest?")
	w := open(t, env, "insights", "7 tui", wide)
	w.see("The last 7 days, only sessions from Terminal")
	w.see("Days in use")
	w.print("Insights")
	w.Resize(narrow)
	w.print("Insights in a small window")
	w.Resize(wide)
	for _, tab := range []string{"Models", "Activity", "Tools", "Skills", "Notable"} {
		w.tab(tab)
		w.Advance(time.Second)
		w.print(tab)
	}
	w.see("Most messages")
	w.Press("tab")
	w.Press("enter")
	w.see("Your last message")
	w.print("A recap")
	w.back()
	w.Press("d")
	w.see("How many days to look back")
	w.Press("tab")
	w.Type("1")
	w.press("Use \"1\"")
	w.see("Today")
	w.tab("Recap")
	w.see("The chat has no session yet")
	w.tab("Inventory")
	w.see("Tool groups")
	w.print("A new session's inventory")
	w.Press("s")
	w.see("Garden plans")
	w.Press("tab")
	w.Type("Garden")
	w.gone("Bread")
	w.Press("down")
	w.Press("enter")
	w.Press("enter")
	w.gone("Inventory for a new session")
	w.tab("Recap")
	w.see("Your last message")
	w.Press("o")
	if len(w.opened) != 1 {
		t.Fatalf("the views opened the sessions %v in the chat", w.opened)
	}
}

func TestUsage(t *testing.T) {
	env, _ := start(t)
	kittest.Model(t, env, nil)
	made := reply(t, env)
	w := open(t, env, "usage", "", wide)
	w.see("The chat has no session yet")
	w.Act(func() { env.SetSession(kit.Session{ID: made, Title: "Greeting"}) })
	w.see("Tokens used in this session")
	w.print("The session's usage")
	for _, tab := range []string{"By day", "By model", "By provider", "Agent and helpers"} {
		w.tab(tab)
		w.see("1 session ·")
		w.print(tab)
	}
	w.Resize(narrow)
	w.print("Usage in a small window")
	w.Resize(wide)
	w.Press("tab")
	w.Press("enter")
	w.see("API calls")
	w.Press("esc")
	w.Press("d")
	w.see("Which period")
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.see("Start date")
	w.write("Date", "2026-01-01")
	w.press("OK")
	w.see("Since ")
	w.Press("m")
	w.see("only sessions with a model")
	w.turn("usage", "reset")
	w.see("Use one of your subscription's saved resets")
	w.press("Yes")
	w.see("no banked usage resets")
}
