package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
)

// choose picks an option of the list with the focus by typing the start of its title, as a person does.
func (r *rig) choose(label, title string) {
	r.t.Helper()
	r.Reach(label)
	// Something else can begin with the same words, such as a tab.
	for range 8 {
		var list bool
		if r.Eval(`document.activeElement.matches('select')`, &list); list {
			break
		}
		r.Press("Tab")
		r.Reach(label)
	}
	r.Until("the choice "+title, `[...document.activeElement.options].some(o => o.text.includes(`+quoted(title)+`))`)
	r.Type(title)
	r.Until("the chosen "+title, `document.activeElement.selectedOptions[0].text.includes(`+quoted(title)+`)`)
}

// openMenu opens a menu from its button and runs one of its lines.
func (r *rig) openMenu(button, line string) {
	r.t.Helper()
	r.Reach(button)
	r.Press("Enter")
	r.Until("the menu", `document.activeElement.matches('.mi')`)
	r.Eval(`[...document.querySelectorAll('.mi')].find(e => e.innerText.startsWith(`+quoted(line)+`)).focus()`, nil)
	r.Press("Enter")
}

// TestCardParts drives everything else about one card: its text, what it waits for, its files, where it works, holding it by hand and who follows it.
func TestCardParts(t *testing.T) {
	var id, note string
	m := newModel(t)
	r := open(t, options{Path: "board", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		quietBoard(r)
		id = addCard(r, &kanbanv1.SaveRequest{Title: text("Port the footer")}).GetId()
		addCard(r, &kanbanv1.SaveRequest{Title: text("Choose the font")})
		talk := ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Create, &sessionsv1.CreateRequest{Title: "The footer talk", Directory: filepath.Dir(r.Dir)})
		ask(r, agentv1connect.NewAgentServiceClient(r.Conn).Send, &agentv1.SendRequest{SessionId: talk.GetSession().GetId(), Text: "Hello"})
		note = filepath.Join(filepath.Dir(r.Dir), "notes.md")
		if err := os.WriteFile(note, []byte("Use Inter."), 0o644); err != nil {
			t.Fatal(err)
		}
	}})
	r.Allow("400", "404")
	r.See("Port the footer")
	r.Press("Escape")
	r.Visit("board/" + id)
	r.Until("the card", `document.querySelector('.carddrawer h2')`)

	r.Reach("Edit")
	r.Press("Enter")
	r.Until("the title", inDialog+` && document.activeElement.value === 'Port the footer'`)
	r.Clear()
	r.Type("Port the footer to Typst")
	r.Reach("Save")
	r.Press("Enter")
	r.Eventually("the new title", func() bool { return whole(r, id).GetTask().GetTitle() == "Port the footer to Typst" })
	r.Until("it on the card", `!`+inDialog+` && document.querySelector('.carddrawer h2').innerText === 'Port the footer to Typst'`)

	r.Reach("Raise the priority")
	r.Press("Enter")
	r.Eventually("the priority", func() bool { return whole(r, id).GetTask().GetPriority() == 1 })

	// A dependency, and without it again.
	r.Reach("Wait for another card")
	r.Press("Enter")
	r.Until("the dialog", inDialog)
	r.choose("It starts once this one is done", "Choose the font")
	r.Reach("Add it")
	r.Press("Enter")
	r.Eventually("the dependency", func() bool {
		return len(whole(r, id).GetParents()) == 1 && whole(r, id).GetTask().GetStatus() == "todo"
	})
	r.Until("it on the card", `document.querySelector('.carddrawer .links')?.innerText.includes('Choose the font')`)
	r.Reach("No longer depend: Choose the font")
	r.Press("Enter")
	r.Eventually("no dependency", func() bool { return len(whole(r, id).GetParents()) == 0 })

	// Where it works. A path that is not whole is refused, and the form keeps it.
	r.Reach("Change where it works")
	r.Press("Enter")
	r.Until("the dialog", inDialog)
	r.choose("Workspace", "A folder that stays")
	r.Reach("Folder")
	r.Type("harbor")
	r.Press("Enter")
	r.Until("the refusal with what was typed", inDialog+`?.querySelector('.outcome.bad, .e')?.innerText.length > 5 && [...`+inDialog+`.querySelectorAll('input')].some(e => e.value === 'harbor')`)
	r.ReachBack("Folder")
	r.Clear()
	r.Type(filepath.Dir(note))
	r.Press("Enter")
	r.Eventually("the folder", func() bool { return whole(r, id).GetTask().GetWorkspacePath() == filepath.Dir(note) })

	// A file of the server's computer, and without it again.
	r.Visit("board/" + id + "?tab=files")
	r.Reach("Or one on the server's computer")
	r.Type(note)
	r.Press("Enter")
	r.Eventually("the file", func() bool {
		return len(whole(r, id).GetAttachments()) == 1 && whole(r, id).GetAttachments()[0].GetName() == "notes.md"
	})
	r.Until("it on the card", `document.querySelector('.carddrawer .line')?.innerText.includes('notes.md')`)
	r.ReachBack("Save")
	r.Press("Enter")
	r.Until("the download", `document.querySelector('.carddrawer .outcome')?.innerText.includes('notes.md is on its way')`)
	// One from the browser's own computer, given to the field as its file dialog gives it.
	r.Eval(`(() => { const f = document.querySelector('.carddrawer input[type=file]'), d = new DataTransfer(); d.items.add(new File(['Seen here.'], 'seen.txt', { type: 'text/plain' })); f.files = d.files; f.dispatchEvent(new Event('change', { bubbles: true })) })()`, nil)
	r.Reach("Attach it")
	r.Press("Enter")
	r.Eventually("the uploaded file", func() bool { return len(whole(r, id).GetAttachments()) == 2 })
	uploaded := whole(r, id).GetAttachments()[1]
	if got := ask(r, kanban(r).Download, &kanbanv1.DownloadRequest{Attachment: uploaded.GetId()}); uploaded.GetName() != "seen.txt" || string(got.GetContent()) != "Seen here." {
		t.Errorf("The server has %s with %q.", uploaded.GetName(), got.GetContent())
	}
	ask(r, kanban(r).Detach, &kanbanv1.DetachRequest{Attachment: uploaded.GetId()})
	r.Until("one file again", `document.querySelectorAll('.carddrawer .line').length === 1`)
	r.Shot("card-files")
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Until("the question", inDialog)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("no file", func() bool { return len(whole(r, id).GetAttachments()) == 0 })

	// Held by hand, with a word that it goes on.
	r.Eventually("the card ready", func() bool {
		if whole(r, id).GetTask().GetStatus() == "todo" {
			ask(r, kanban(r).Move, &kanbanv1.MoveRequest{Id: id, Verb: "promote"})
		}
		return whole(r, id).GetTask().GetStatus() == "ready"
	})
	r.Visit("board/" + id + "?tab=attempts")
	r.Reach("Take it yourself")
	r.Press("Enter")
	r.Eventually("the hand claim", func() bool {
		runs := whole(r, id).GetRuns()
		return len(runs) == 1 && runs[0].GetLeaseSeconds() > 0 && whole(r, id).GetTask().GetStatus() == "running"
	})
	r.Reach("How it goes")
	r.Type("Half done")
	r.Press("Enter")
	r.Eventually("the word", func() bool {
		for _, e := range ask(r, kanban(r).Events, &kanbanv1.EventsRequest{Task: id, Kinds: []string{"heartbeat"}}).GetEvents() {
			if strings.Contains(e.GetPayload(), "Half done") {
				return true
			}
		}
		return false
	})
	r.Shot("card-held")

	// A chat that follows it, and no longer.
	r.Visit("board/" + id + "?tab=tell")
	r.Reach("Chat app")
	r.Type("telegram")
	r.Reach("Chat ID")
	r.Type("4242")
	r.Press("Enter")
	subs := func() int {
		return len(ask(r, kanban(r).Subscriptions, &kanbanv1.SubscriptionsRequest{Id: id}).GetSubscriptions())
	}
	// This server has no such chat app. It says so, and what was typed stays.
	r.Until("the refusal with what was typed", `document.querySelector('.carddrawer .outcome.bad')?.innerText.includes('telegram') && [...document.querySelectorAll('.carddrawer input')].some(e => e.value === '4242')`)
	r.ReachBack("Conversation")
	r.Until("the conversations", `document.activeElement.innerText.includes('The footer talk')`)
	r.Type("The foo")
	r.Reach("Add it")
	r.Press("Enter")
	r.Eventually("the follower", func() bool { return subs() == 1 })
	r.Until("it on the card", `document.querySelector('.carddrawer .line')?.innerText.includes('A conversation')`)
	r.ReachBack("Stop")
	r.Press("Enter")
	r.Eventually("no follower", func() bool { return subs() == 0 })
}

// TestBoardUpkeep drives the board itself: who takes cards, what would start, another board, a swarm with its blackboard, the export and the import.
func TestBoardUpkeep(t *testing.T) {
	r := open(t, options{Path: "board?view=planning", Prepare: func(r *rig) {
		quietBoard(r)
		addCard(r, &kanbanv1.SaveRequest{Title: text("Port the footer")})
	}})
	r.Allow("409", "400")
	k := kanban(r)
	r.See("Cards without an assignee go to")
	r.Press("Escape")
	r.choose("Cards without an assignee go to", "default")
	r.Eventually("the fallback profile", func() bool {
		return ask(r, k.Orchestration, &kanbanv1.OrchestrationRequest{}).GetDefaultAssignee() == "default"
	})
	r.Reach("Split rough cards by itself")
	r.Until("the switch free again", `!document.activeElement.hasAttribute('aria-disabled')`)
	r.Press("Space")
	r.Eventually("the switch", func() bool { return !ask(r, k.Orchestration, &kanbanv1.OrchestrationRequest{}).GetAutoDecompose() })
	r.Reach("See what would start")
	r.Press("Enter")
	r.Until("the answer of the server", `document.querySelector('.page:not([hidden]) .deskmain > .scroll .outcome')?.innerText.length > 5`)
	r.Shot("board-planning")
	if status := cardOf(r, "Port the footer").GetStatus(); status != "ready" {
		t.Errorf("Looking at what would start left the card %s.", status)
	}

	// Another board. A name that is taken is refused, with what was typed.
	r.Visit("board?view=boards")
	r.Until("the boards", `document.querySelector('.page:not([hidden]) .srv')`)
	r.Press("n")
	r.Until("the name", inDialog+` && document.activeElement.matches('input.in')`)
	r.Type("Default")
	r.Press("Enter")
	r.Until("the refusal", inDialog+`?.querySelector('.outcome.bad')?.innerText.length > 5 && `+inDialog+`.querySelector('input').value === 'Default'`)
	r.ReachBack("Name")
	r.Clear()
	r.Type("Harborline")
	r.Press("Enter")
	board := func(slug string) *kanbanv1.Board {
		for _, b := range ask(r, k.Boards, &kanbanv1.BoardsRequest{Archived: true}).GetBoards() {
			if b.GetSlug() == slug {
				return b
			}
		}
		return nil
	}
	r.Eventually("the board", func() bool { return board("harborline").GetName() == "Harborline" })
	r.Until("the board on the page", `document.querySelector('.page:not([hidden]) .crumb h1').innerText === 'Harborline'`)
	r.See("No task yet")
	r.Until("the focus on the action that fills it", `document.activeElement.matches('.empty .btn')`)

	// A swarm on it, with something on its blackboard.
	r.openMenu("More", "New swarm")
	r.Until("the dialog", inDialog)
	r.Until("the goal", `document.activeElement.matches('textarea')`)
	r.Type("Every invoice has a footer")
	r.Reach("What it does")
	r.Type("Write the footer")
	r.Reach("Start it")
	r.Press("Enter")
	var root string
	r.Eventually("the swarm", func() bool {
		for _, row := range ask(r, k.Tasks, &kanbanv1.TasksRequest{Board: "harborline"}).GetTasks() {
			if row.GetRole() == "swarm_root" {
				root = row.GetId()
			}
		}
		return root != ""
	})
	r.Until("the swarm open", `!`+inDialog+` && document.querySelector('.carddrawer h2')`)
	r.Visit("board/" + root + "?board=harborline&tab=swarm")
	r.Reach("Key")
	r.Type("font")
	r.Reach("Value")
	r.Type("Inter")
	r.Reach("Post it")
	r.Press("Enter")
	r.Eventually("the value on the blackboard", func() bool {
		for _, e := range ask(r, k.Blackboard, &kanbanv1.BlackboardRequest{Board: "harborline", Root: root}).GetEntries() {
			if e.GetKey() == "font" && e.GetValue() == `"Inter"` {
				return true
			}
		}
		return false
	})
	r.Until("it on the card", `document.querySelector('.carddrawer .cardscroll').innerText.includes('font')`)
	r.Shot("board-swarm")

	// The board as an archive, and back as another one.
	r.Visit("board?view=boards")
	r.Until("the boards", `document.querySelectorAll('.page:not([hidden]) .srv').length === 2`)
	r.Eval(`[...document.querySelectorAll('.page:not([hidden]) .srv')].find(e => e.innerText.includes('Harborline')).focus()`, nil)
	r.Reach("Export")
	r.Press("Enter")
	r.Until("the dialog", inDialog)
	r.Reach("Save it to this computer")
	r.Press("Space")
	to := filepath.Join(filepath.Dir(r.Dir), "copy.zip")
	r.Reach("Folder or file on the server's computer")
	r.Type(to)
	r.Press("Enter")
	r.Until("the answer", inDialog+`?.querySelector('.outcome')?.innerText.length > 10`)
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(r.Dir), "copy*"))
	if len(matches) != 1 {
		t.Fatalf("The export left %v: %s", matches, r.text())
	}
	r.Press("Escape")
	r.ReachBack("Import a board")
	r.Press("Enter")
	r.Until("the dialog", inDialog)
	r.Reach("Or one on the server's computer")
	r.Type(matches[0])
	r.Reach("Short name")
	r.Type("harbor-copy")
	r.Press("Enter")
	r.Eventually("the imported board", func() bool { return board("harbor-copy").GetTotal() == board("harborline").GetTotal() })

	// Archived, and deleted for good only after that.
	r.Visit("board?view=boards")
	r.Until("the boards", `document.querySelectorAll('.page:not([hidden]) .srv').length === 3`)
	for _, step := range []struct{ button, question, archived string }{{"Archive", "Archive Harborline?", "false"}, {"Delete for good", "for good?", "true"}} {
		r.Eval(`[...document.querySelectorAll('.page:not([hidden]) .srv')].find(e => e.innerText.includes('Harborline') && e.innerText.includes('archived') === `+step.archived+`).focus()`, nil)
		r.Reach(step.button)
		r.Press("Enter")
		r.Until("the question", inDialog+`?.innerText.includes(`+quoted(step.question)+`)`)
		r.ReachBack(strings.Fields(step.button)[0])
		r.Press("Enter")
		r.Until("the question gone", `!`+inDialog)
		r.Eventually("the step on the server", func() bool {
			archived, total := 0, 0
			for _, b := range ask(r, k.Boards, &kanbanv1.BoardsRequest{Archived: true}).GetBoards() {
				total++
				if b.GetArchived() {
					archived++
				}
			}
			return step.button == "Archive" && archived == 1 || step.button != "Archive" && total == 2
		})
	}
}
