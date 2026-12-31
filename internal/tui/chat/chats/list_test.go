package chats_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

const (
	upload  = "20260101_000001_aaaaaa"
	garden  = "20260101_000002_bbbbbb"
	notes   = "20260101_000003_cccccc"
	numbers = "20260101_000004_dddddd"
)

// open starts the window with the usual conversations and the list open.
func open(t *testing.T, model *harness.Model, o harness.Options, more ...told) *harness.Rig {
	t.Helper()
	o.Prepare = func(_ string, conn link.Conn) { keep(t, conn, append(usual(), more...)...) }
	r := start(t, model, o)
	r.Keys("alt+l")
	r.See("Conversations")
	onList(r)
	return r
}

// onList waits until the list has the focus and its rows.
func onList(r *harness.Rig) {
	r.T.Helper()
	defer func() {
		if r.T.Failed() {
			r.T.Logf("The focus is on %s, and the row is %q.", r.Focus(), selected(r))
		}
	}()
	r.Until("the focus on a row of the list", func() bool { return r.Focus() == "listbox Conversations" && selected(r) != "" })
}

func field(r *harness.Rig) {
	r.T.Helper()
	r.Until("the message field", func() bool { return r.Focus() == "textbox Message" })
}

func TestArrowsDoNotSwitchAndEnterOpens(t *testing.T) {
	for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
		t.Run(name, func(t *testing.T) {
			r := open(t, nil, harness.Options{Size: size})
			r.Keys("down", "down")
			if r.Shows("TRANSCRIPT") {
				t.Fatal("The arrows switched the conversation.")
			}
			if at := selected(r); at != "Release notes" {
				t.Fatalf("The arrows went to %q.", at)
			}
			r.Keys("enter")
			r.See("TRANSCRIPT " + notes)
			field(r)
		})
	}
}

func TestReadsWhatIsOnScreenOnce(t *testing.T) {
	const fresh = "20260101_000005_eeeeee"
	r := open(t, nil, harness.Options{}, told{id: fresh, title: "Something new", ago: 3 * time.Hour, folder: "/srv/new", said: []string{"Look at this.", "It is new."}})
	pick(r, "Something new")
	r.Keys("u")
	r.Until("the unread mark", func() bool { return get(t, r.Conn, fresh).GetUnread() })
	r.Keys("/", "esc")
	r.See("Unread")
	pick(r, "Something new")
	r.Keys("enter")
	r.See("TRANSCRIPT " + fresh)
	r.Until("the conversation to be read", func() bool { return !get(t, r.Conn, fresh).GetUnread() })
	revision := get(t, r.Conn, fresh).GetRuntimeRevision()
	r.Advance(time.Second)
	if now := get(t, r.Conn, fresh).GetRuntimeRevision(); now != revision {
		t.Fatalf("Reading went on without new activity: revision %d became %d.", revision, now)
	}
}

func TestSearchFindsNamesAndWords(t *testing.T) {
	r := open(t, nil, harness.Options{})
	r.Keys("/")
	r.Type("garden")
	r.See("1 match")
	r.Keys("end", "ctrl+u")
	r.Type("sprocket")
	r.See("Said in a conversation")
	r.Keys("enter", "end")
	r.Until("the message", func() bool { return selected(r) == "Release notes" })
	r.Keys("enter")
	r.See("TRANSCRIPT " + notes)
	r.See("SHOWS MESSAGE ")
}

// TestSearchCommandOpensTheList runs the server's /search in a conversation, which opens the list on what it looks for.
func TestSearchCommandOpensTheList(t *testing.T) {
	r := open(t, harness.NewModel(t), harness.Options{})
	pick(r, "Release notes")
	r.Keys("enter")
	r.See("TRANSCRIPT " + notes)
	r.Keys("esc")
	field(r)
	r.Type("/search hostas")
	r.Keys("enter")
	r.See("Said in a conversation")
	r.See("Plan the garden")
	onList(r)
}

func TestSearchErrorIsNotEmpty(t *testing.T) {
	r := open(t, nil, harness.Options{})
	r.Keys("/")
	r.Paste(strings.Repeat("nowhere ", 40))
	r.See("The names could not be searched.")
	r.See("Shorten it and search again.")
	if r.Shows("No conversation has these words") {
		t.Fatal("A failed search claims that nothing was found.\n" + r.Text())
	}
	r.Shot("search-error")
	r.Keys("esc", "/")
	r.Type("zzzyx")
	r.See("No conversation has these words.")
}

func TestRename(t *testing.T) {
	r := open(t, nil, harness.Options{})
	pick(r, "Plan the garden")
	r.Keys("/", "esc")
	onList(r)
	r.Keys("r", "end", "ctrl+u")
	r.Type("Release notes")
	r.Keys("enter")
	r.See("Not saved.")
	r.See("\"Release notes\" already")
	if !strings.HasPrefix(r.Focus(), "textbox") {
		t.Fatalf("The refused name lost the focus to %s.\n%s", r.Focus(), r.Text())
	}
	if title := get(t, r.Conn, garden).GetTitle(); title != "Plan the garden" {
		t.Fatalf("The conversation is called %q.", title)
	}
	r.Shot("rename-refused")
	r.Type(" of the garden")
	r.Keys("enter")
	r.Until("the name", func() bool { return get(t, r.Conn, garden).GetTitle() == "Release notes of the garden" })
	onList(r)
	r.Keys("r")
	r.Type("no")
	r.Keys("esc")
	onList(r)
	if title := get(t, r.Conn, garden).GetTitle(); title != "Release notes of the garden" {
		t.Fatalf("Esc saved the name %q.", title)
	}
}

// TestRenameInASearch has another window rename the conversation while the person writes its name in a search that no longer finds it.
func TestRenameInASearch(t *testing.T) {
	r := open(t, nil, harness.Options{})
	pick(r, "Plan the garden")
	r.Keys("r")
	if _, err := service(r.Conn).Rename(background(t), &sessionsv1.RenameRequest{Id: garden, Title: "Dig the pond"}); err != nil {
		t.Fatal(err)
	}
	r.See("Dig the pond") // The recent conversations beside the list have the new name.
	r.Advance(500 * time.Millisecond)
	r.Keys("end", "ctrl+u")
	r.Type("Plan the pond")
	r.Keys("enter")
	r.Until("the name", func() bool { return get(t, r.Conn, garden).GetTitle() == "Plan the pond" })
	onList(r)
}

func TestPinArchiveAndTakeBack(t *testing.T) {
	r := open(t, nil, harness.Options{Size: harness.Small})
	pick(r, "Release notes")
	r.Keys("p")
	r.Until("the pin", func() bool { return get(t, r.Conn, notes).GetPinned() })
	r.Keys("/", "esc")
	r.See("Pinned")
	r.Shot("pinned-small")
	pick(r, "Release notes")
	r.Keys("p")
	r.Until("no pin", func() bool { return !get(t, r.Conn, notes).GetPinned() })
	r.Advance(300 * time.Millisecond)
	r.Keys("a")
	r.Until("the archive", func() bool { return get(t, r.Conn, notes).GetArchived() })
	r.Keys("/", "esc")
	r.Gone("Release notes")
	r.Keys("v")
	r.See("Archived")
	r.See("Release notes")
	pick(r, "Release notes")
	r.Keys("a")
	r.Until("the conversation back", func() bool { return !get(t, r.Conn, notes).GetArchived() })
}

func TestBranch(t *testing.T) {
	r := open(t, nil, harness.Options{})
	pick(r, "Plan the garden")
	r.Keys("b")
	var made *sessionsv1.Session
	r.Until("the branch", func() bool {
		for _, s := range all(t, r.Conn) {
			if s.GetParentId() == garden && s.GetRelation() == "branch" {
				made = s
			}
		}
		return made != nil
	})
	r.See("TRANSCRIPT " + made.GetId())
	field(r)
	r.Shot("branch")
}

// TestBranchOfASummarizedConversation branches a conversation of which a summary took messages from the model. All of them are in the branch.
func TestBranchOfASummarizedConversation(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{})
	const many = 26
	for i := range many {
		text := fmt.Sprintf("Question number %d", i)
		if i > 0 && i < 10 { // Long enough that a summary is shorter.
			text += strings.Repeat(" and some more to read about it", 60)
		}
		field(r)
		r.Paste(text)
		r.Keys("enter")
		r.Until(fmt.Sprint("reply ", i), func() bool {
			held := all(t, r.Conn)
			return len(held) == 1 && held[0].GetMessages() == int64(2*(i+1)) && len(busy(r)) == 0
		})
	}
	stored := func(id string) []*sessionsv1.Message {
		got, err := service(r.Conn).Page(background(t), &sessionsv1.PageRequest{Id: id, View: "all"})
		if err != nil {
			t.Fatal(err)
		}
		return got.GetMessages()
	}
	whole := all(t, r.Conn)[0]
	r.Type("/compress")
	r.Keys("enter")
	r.Until("the summary", func() bool {
		return slices.ContainsFunc(stored(whole.GetId()), (*sessionsv1.Message).GetSummary) && len(busy(r)) == 0
	})
	r.Keys("alt+l")
	onList(r)
	r.Keys("b")
	var made *sessionsv1.Session
	r.Until("the branch", func() bool {
		for _, s := range all(t, r.Conn) {
			if s.GetRelation() == "branch" {
				made = s
			}
		}
		return made != nil
	})
	got := stored(made.GetId())
	for i := range many {
		words := fmt.Sprintf("Question number %d ", i)
		if !slices.ContainsFunc(got, func(m *sessionsv1.Message) bool { return strings.HasPrefix(m.GetText()+" ", words) }) {
			t.Errorf("The branch lacks %q.", words)
		}
	}
}

func TestDelete(t *testing.T) {
	r := open(t, nil, harness.Options{})
	pick(r, "Release notes")
	r.Keys("enter")
	r.See("TRANSCRIPT " + notes)
	pickAgain(r, "Release notes")
	r.Keys("d")
	r.See("Delete Release notes?")
	r.Shot("delete")
	r.Keys("esc")
	r.Gone("Delete Release notes?")
	get(t, r.Conn, notes)
	onList(r)
	r.Keys("d")
	r.See("Delete Release notes?")
	agree(r, "Delete")
	r.Until("the delete", func() bool {
		return !slices.ContainsFunc(all(t, r.Conn), func(s *sessionsv1.Session) bool { return s.GetId() == notes })
	})
	r.Gone("TRANSCRIPT " + notes)
}

// pickAgain goes back to the list, which is open beside the conversation, and picks a row.
func pickAgain(r *harness.Rig, words string) {
	r.T.Helper()
	r.Keys("alt+l", "alt+l")
	onList(r)
	r.Keys("/", "esc")
	pick(r, words)
}

// agree answers the question on screen with the button that says yes.
func agree(r *harness.Rig, yes string) {
	r.T.Helper()
	if at := r.Focus(); at == "button Cancel" || at == "button No" { // The two answers are one stop, and the arrows go between them.
		r.Keys("left")
	}
	r.TabTo("button", yes)
	r.Keys("enter")
}

func busy(r *harness.Rig) []*agentv1.LiveSession {
	var all []*agentv1.LiveSession
	for _, s := range r.Root().Read(r.Link.Ongoing()) {
		if s.GetBusy() {
			all = append(all, s)
		}
	}
	return all
}

// TestMarksAndBlockedDelete has one conversation that works and one that waits for an approval. The reply that runs blocks a delete.
func TestMarksAndBlockedDelete(t *testing.T) {
	model := harness.NewModel(t)
	release := make(chan struct{})
	model.On("slow work", harness.Say{Text: "It took a while.", Until: release})
	model.On("remove it", harness.Say{Tool: "terminal", Args: map[string]any{"command": "rm -rf /tmp/icebath-nothing-here"}}, harness.Say{Text: "Gone."})
	r := open(t, model, harness.Options{})
	r.Keys("esc")
	field(r)
	r.Type("slow work please")
	r.Keys("enter")
	r.Until("a running reply", func() bool { return len(busy(r)) == 1 })
	slow := busy(r)[0].GetSessionId()
	r.Keys("alt+l")
	onList(r)
	r.Keys("n")
	field(r)
	r.Type("remove it now")
	r.Keys("enter")
	r.Until("a request", func() bool { return len(r.Root().Read(r.Link.Waiting())) == 1 })
	r.Keys("alt+l", "alt+l")
	r.See("Needs you")
	r.See("Needs approval")
	r.See("Working")
	if text := r.Text(); strings.Index(text, "Needs you") > strings.LastIndex(text, "Working") {
		t.Fatal("What works stands above what needs the person.\n" + text)
	}
	r.Shot("marks")

	agent := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn())
	if _, err := agent.Send(background(t), &agentv1.SendRequest{SessionId: slow, Text: "and then this"}); err != nil {
		t.Fatal(err)
	}
	onList(r)
	r.Keys("home")
	for range 12 {
		if strings.HasPrefix(selected(r), "slow work") {
			break
		}
		r.Keys("down")
	}
	r.Keys("d")
	r.See("Delete slow work")
	agree(r, "Delete")
	r.See("Clear what blocks it, then delete it?")
	r.Shot("blocked")
	agree(r, "Clear and delete")
	r.See("\"slow work please\" has")
	get(t, r.Conn, slow)
	close(release)
}

func TestIdleOnesAreShownBeforeTheyAreArchived(t *testing.T) {
	const old = "20260101_000006_ffffff"
	r := open(t, nil, harness.Options{}, told{id: old, title: "Long forgotten", ago: 60 * day, folder: "/srv/old", said: []string{"Is anybody there?", "Yes."}})
	r.Keys("shift+a")
	r.See("1 conversation, last used before")
	r.Shot("idle-found")
	if get(t, r.Conn, old).GetArchived() {
		t.Fatal("The dry run archived it.")
	}
	r.Type("abc")
	r.Until("the server's complaint", func() bool { return !r.Shows("1 conversation, last used before") && !r.Shows("Loading") })
	r.Shot("idle-problem")
	r.Keys("backspace", "backspace", "backspace")
	r.Type("5d")
	r.See("2 conversations, last used before")
	agree(r, "Archive 2 conversations")
	r.Until("both archived", func() bool { return get(t, r.Conn, old).GetArchived() && get(t, r.Conn, numbers).GetArchived() })
	r.See("Archived 2 conversations.")
	if get(t, r.Conn, notes).GetArchived() {
		t.Fatal("It archived a conversation that is not idle.")
	}
}

// TestManyConversations has 500 of them. The list has to reach the last, and the row under the cursor has to stay on its line while others
// come above it.
func TestManyConversations(t *testing.T) {
	var many []told
	for i := range 500 {
		many = append(many, told{id: fmt.Sprintf("20250101_%06d_abcdef", i), title: fmt.Sprintf("Number %03d", i), ago: 10*day + time.Duration(i)*time.Hour, folder: "/srv/many", said: []string{fmt.Sprintf("Question %d", i), "Answer."}})
	}
	r := open(t, nil, harness.Options{}, many...)
	began := time.Now()
	for range 60 {
		r.Press("down")
		r.Advance(16 * time.Millisecond)
	}
	each := time.Since(began) / 60
	t.Logf("A step takes %s.", each)
	if each > 30*time.Millisecond {
		t.Errorf("A step in the list takes %s.", each)
	}
	line := func(words string) int {
		return slices.IndexFunc(strings.Split(r.Text(), "\n"), func(row string) bool { return strings.Contains(row, words) })
	}
	at := selected(r)
	before := line(at)
	keep(t, r.Conn, told{id: "20260101_000007_111111", title: "Came just now", ago: time.Minute, folder: "/srv/many", said: []string{"Hello", "Hi."}},
		told{id: "20260101_000008_222222", title: "Came as well", ago: time.Minute, folder: "/srv/many", said: []string{"Hello", "Hi."}})
	for range 20 {
		time.Sleep(50 * time.Millisecond)
		r.Advance(100 * time.Millisecond)
	}
	if selected(r) != at || line(at) != before {
		t.Fatalf("The row %q on line %d became %q on line %d.\n%s", at, before, selected(r), line(selected(r)), r.Text())
	}
	r.Keys("home")
	r.See("Came as well")
	r.Until("the last one", func() bool { r.Keys("end"); return strings.HasPrefix(selected(r), "Number 499") })
	r.Shot("many")
}

// TestCopy reads the clipboard back. A conversation that a clipboard cannot take is refused in words.
func TestCopy(t *testing.T) {
	const long = "20260101_000009_333333"
	r := open(t, nil, harness.Options{}, told{id: long, title: "The long one", ago: 5 * time.Hour, folder: "/srv/long", said: []string{"Go on.", strings.Repeat("on and on ", 9000)}})
	pick(r, "Plan the garden")
	r.Keys("c")
	r.See("Copied 2 messages")
	want := "# Plan the garden\n\n**You**\n\nWhat grows in the shade?\n\n**The agent**\n\nFerns and hostas both like the shade.\n"
	if got, err := r.Terminal().ReadClipboard(); err != nil || got != want {
		t.Fatalf("The clipboard holds %q (%v).", got, err)
	}
	r.Keys("y")
	r.See("Copied the ID")
	if got, err := r.Terminal().ReadClipboard(); err != nil || got != garden {
		t.Fatalf("The clipboard holds %q (%v).", got, err)
	}
	r.Keys("c")
	r.Until("the conversation on the clipboard again", func() bool { got, _ := r.Terminal().ReadClipboard(); return got == want })
	r.Keys("/", "esc")
	pick(r, "The long one")
	r.Keys("c")
	r.See("Copy the conversation failed")
	r.See("Export it to a file with E")
	r.Shot("copy-refused")
	if got, _ := r.Terminal().ReadClipboard(); got != want {
		t.Fatal("The refused copy changed the clipboard.")
	}
	r.Keys("/", "esc")
	pick(r, "Release notes")
	r.Keys("enter")
	r.See("TRANSCRIPT " + notes)
	r.Keys("alt+x")
	r.See("The whole conversation")
	r.TabTo("button", "Copy the conversation")
	r.Keys("enter")
	r.Until("the other conversation on the clipboard", func() bool {
		got, _ := r.Terminal().ReadClipboard()
		return strings.HasPrefix(got, "# Release notes\n")
	})
}

// TestTheKeyboardStaysAsTheListEmptiesAndFills has another window delete the last conversation and store one again. What takes the place of
// the list takes the keyboard too, and gives it back.
func TestTheKeyboardStaysAsTheListEmptiesAndFills(t *testing.T) {
	r := start(t, nil, harness.Options{Prepare: func(_ string, conn link.Conn) { keep(t, conn, usual()[1]) }})
	r.Keys("alt+l")
	onList(r)
	for range 3 {
		if _, err := service(r.Conn).Delete(background(t), &sessionsv1.DeleteRequest{Id: garden}); err != nil {
			t.Fatal(err)
		}
		r.See("No conversations")
		r.Until("the button of the empty list", func() bool { return r.Focus() == "button Start one" })
		keep(t, r.Conn, usual()[1])
		onList(r)
	}
}
