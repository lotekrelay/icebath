package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
)

// kanban is the board's service over the terminal's connection.
func kanban(r *rig) kanbanv1connect.KanbanServiceClient {
	return kanbanv1connect.NewKanbanServiceClient(r.Conn)
}

// addCard puts a card on the board from outside the browser.
func addCard(r *rig, request *kanbanv1.SaveRequest) *kanbanv1.Row {
	r.t.Helper()
	return ask(r, kanban(r).Save, request).GetTask()
}

// cardOf reads a card back from the server by its title.
func cardOf(r *rig, title string) *kanbanv1.Row {
	r.t.Helper()
	for _, row := range ask(r, kanban(r).Tasks, &kanbanv1.TasksRequest{Archived: true}).GetTasks() {
		if row.GetTitle() == title {
			return row
		}
	}
	return nil
}

func whole(r *rig, id string) *kanbanv1.TaskResponse {
	r.t.Helper()
	return ask(r, kanban(r).Task, &kanbanv1.TaskRequest{Id: id})
}

// inColumn is a condition: the card with a title is drawn in a column.
func inColumn(title, column string) string {
	return `[...document.querySelectorAll('[data-col="` + column + `"] .card')].some(e => e.innerText.includes(` + quoted(title) + `))`
}

// onCard waits for a card and puts the focus on it the way the arrows do.
func (r *rig) onCard(title string) {
	r.t.Helper()
	find := `[...document.querySelectorAll('.card')].find(e => e.innerText.includes(` + quoted(title) + `))`
	r.Until("the card "+title, find)
	r.Until("the focus on the card "+title, `(() => { const e = `+find+`; e?.focus(); return document.activeElement === e })()`)
}

func text(s string) *string { return &s }
func number(n int32) *int32 { return &n }

// blockedCard is a card a person has to answer.
func blockedCard(r *rig, title, question string) *kanbanv1.Row {
	r.t.Helper()
	row := addCard(r, &kanbanv1.SaveRequest{Title: &title, Priority: number(4)})
	return ask(r, kanban(r).Move, &kanbanv1.MoveRequest{Id: row.GetId(), Verb: "block", Kind: "needs_input", Reason: question}).GetTask()
}

// quietBoard keeps the server from starting cards, so a test decides what happens to them.
func quietBoard(r *rig) { set(r, "kanban_dispatch.enabled", "false") }

// TestBoardCards makes a card, moves it with the keys and with the pointer, gives it a time, comments on it and answers a question, and reads
// each change back from the server.
func TestBoardCards(t *testing.T) {
	r := open(t, options{Path: "board", Prepare: func(r *rig) {
		quietBoard(r)
		addCard(r, &kanbanv1.SaveRequest{Title: text("Port the invoice footer"), Body: text("Use `templates/footer.typ`."), Priority: number(2)})
		addCard(r, &kanbanv1.SaveRequest{Title: text("Backfill the audit events"), Priority: number(3)})
		addCard(r, &kanbanv1.SaveRequest{Title: text("Rotate the certificates"), Priority: number(1)})
		blockedCard(r, "Move CI to arm64", "Which account pays for the runners?")
	}})
	r.See("Port the invoice footer")
	r.Press("Escape")
	r.Shot("board")

	// Every column shows, and the ones without a card are labelled spines.
	r.Until("eight columns", `document.querySelectorAll('.board > [data-col]').length === 8`)
	r.Until("folded empty columns", `document.querySelectorAll('.board > .spine').length === 6 && document.querySelector('.spine[data-col=done]').innerText.includes('Done')`)
	r.Until("the question on the card", inColumn("Which account pays for the runners?", "blocked"))
	r.Until("why ready cards wait, in the server's words", `document.querySelector('.bars .note')?.innerText.length > 30`)

	// A card from the keyboard, with an assignee.
	r.Press("n")
	r.Until("the title field", inDialog+` && document.activeElement.matches('input.in')`)
	r.Type("Write the release notes")
	r.Reach("Details")
	r.Type("Two paragraphs.")
	r.Reach("Assignee")
	r.Type("def")
	r.Shot("board-new")
	r.Reach("Add the card")
	r.Press("Enter")
	r.Eventually("the card with its assignee", func() bool {
		c := cardOf(r, "Write the release notes")
		return c.GetAssignee() == "default" && c.GetBody() == "Two paragraphs." && c.GetStatus() == "ready"
	})
	r.Until("the new card open", `document.querySelector('.carddrawer h2')?.innerText === 'Write the release notes'`)
	r.Until("why it waits, on the card", `document.querySelector('.carddrawer .note')?.innerText.includes('Why it waits')`)
	r.Press("Escape")
	r.Until("the card closed", `!document.querySelector('.carddrawer')`)

	// By keyboard: pick it up, go to a column that takes it, put it down, say why.
	r.onCard("Port the invoice footer")
	r.Press("Space")
	r.Until("the refused column with its reason", `document.querySelector('[data-col=triage].refuse')`)
	r.Press("ArrowRight")
	r.Until("the place in the next column that takes it", `document.querySelector('[data-col=blocked].over .slot')`)
	r.Shot("board-held")
	r.Press("Enter")
	r.Until("the question of the move", inDialog+`?.innerText.includes('What it waits for')`)
	r.Reach("Input")
	r.Press("Space")
	r.Reach("Why")
	r.Type("Which font do we use?")
	r.Shot("board-move")
	r.Press("Enter")
	r.Eventually("the card blocked by the keys", func() bool {
		c := cardOf(r, "Port the invoice footer")
		return c.GetStatus() == "blocked" && c.GetBlockKind() == "needs_input"
	})
	r.Until("the card in its new column", inColumn("Port the invoice footer", "blocked"))
	r.Until("the focus still on it", `document.activeElement.innerText.includes('Port the invoice footer')`)

	// By pointer: the same dialog, the same end.
	r.Drag(cardAt("Backfill the audit events"), `[data-col=blocked]`)
	r.Until("the question of the move", inDialog+`?.innerText.includes('What it waits for')`)
	r.Reach("Input")
	r.Press("Space")
	r.Reach("Why")
	r.Type("Which font do we use?")
	r.Press("Enter")
	r.Eventually("the card blocked by the pointer", func() bool { return cardOf(r, "Backfill the audit events").GetStatus() == "blocked" })
	keys, pointer := cardOf(r, "Port the invoice footer"), cardOf(r, "Backfill the audit events")
	if keys.GetBlockKind() != pointer.GetBlockKind() || keys.GetStatus() != pointer.GetStatus() {
		t.Errorf("The keys left %s/%s and the pointer %s/%s.", keys.GetStatus(), keys.GetBlockKind(), pointer.GetStatus(), pointer.GetBlockKind())
	}

	// A card that waits for a time carries it.
	r.onCard("Rotate the certificates")
	r.Press("m")
	r.Until("the moves", `document.activeElement.matches('.mi')`)
	r.Eval(`[...document.querySelectorAll('.mi')].find(e => e.innerText.startsWith('Schedule')).focus()`, nil)
	r.Press("Enter")
	r.Until("the time field", inDialog+` && document.activeElement.type === 'datetime-local'`)
	r.Reach("Tomorrow at 9")
	r.Press("Enter")
	r.Shot("board-schedule")
	r.Reach("Move it")
	r.Press("Enter")
	r.Eventually("the wake time", func() bool {
		c := cardOf(r, "Rotate the certificates")
		at := c.GetUntil().AsTime().Local()
		return c.GetStatus() == "scheduled" && c.GetUntil() != nil && at.Hour() == 9 && at.After(time.Now()) && at.Before(time.Now().Add(49*time.Hour))
	})
	r.Until("the wake time on the card", inColumn("Wakes", "scheduled"))

	// The question of a blocked card is answered where it is asked.
	r.onCard("Move CI to arm64")
	r.Press("Enter")
	r.Until("the question with the focus on the answer", `document.querySelector('.carddrawer .ask')?.innerText.includes('Which account pays for the runners?') && document.activeElement.getAttribute('aria-label') === 'Your answer'`)
	r.Shot("board-card")
	r.Type("The production account")
	time.Sleep(700 * time.Millisecond) // A question that just came takes no answer yet.
	r.Press("Enter")
	r.Eventually("the card back at work", func() bool { return cardOf(r, "Move CI to arm64").GetStatus() == "ready" })
	r.Until("the question gone", `!document.querySelector('.carddrawer .ask')`)
	id := cardOf(r, "Move CI to arm64").GetId()
	if comments := whole(r, id).GetComments(); len(comments) == 0 || !strings.Contains(fmt.Sprint(comments), "The production account") {
		t.Errorf("The answer is not on the card: %v", comments)
	}

	// A comment shows as soon as it is posted.
	r.Reach("A comment")
	r.Type("The quota is raised.")
	r.Press("Enter")
	r.Until("the comment on the page", `document.querySelector('.carddrawer .log')?.innerText.includes('The quota is raised.') && document.activeElement.value === ''`)
	if comments := whole(r, id).GetComments(); !strings.Contains(fmt.Sprint(comments), "The quota is raised.") {
		t.Errorf("The comment is not on the server: %v", comments)
	}
	// One that comes from somewhere else shows by itself.
	ask(r, kanban(r).Comment, &kanbanv1.CommentRequest{Id: id, Text: "Seen from the terminal."})
	r.Until("the other comment", `document.querySelector('.carddrawer .log')?.innerText.includes('Seen from the terminal.')`)
	r.Shot("board-comment")
}

// TestBoardBulk changes the chosen cards and no other.
func TestBoardBulk(t *testing.T) {
	r := open(t, options{Path: "board", Prepare: func(r *rig) {
		quietBoard(r)
		for _, title := range []string{"First of three", "Second of three", "Not chosen"} {
			addCard(r, &kanbanv1.SaveRequest{Title: &title})
		}
	}})
	r.See("Not chosen")
	r.Press("Escape")
	r.onCard("First of three")
	r.Press("x")
	r.onCard("Second of three")
	r.Press("x")
	r.See("2 chosen")
	r.Shot("board-chosen")
	r.Press("e")
	r.Until("the dialog", inDialog+`?.innerText.includes('Change 2 cards')`)
	r.Reach("Assignee")
	r.Type("def")
	r.Reach("Priority")
	r.Type("3")
	r.Shot("board-bulk")
	r.Reach("Change them")
	r.Press("Enter")
	r.Eventually("the change on both", func() bool {
		a, b := cardOf(r, "First of three"), cardOf(r, "Second of three")
		return a.GetAssignee() == "default" && b.GetAssignee() == "default" && a.GetPriority() == 3 && b.GetPriority() == 3
	})
	if c := cardOf(r, "Not chosen"); c.GetAssignee() != "" || c.GetPriority() != 0 {
		t.Errorf("The card that was not chosen changed: %v", c)
	}
	r.Until("nothing chosen any more", `!document.querySelector('.card.chosen')`)
}

// cardAt is an expression for the element of a card.
func cardAt(title string) string {
	return `[...document.querySelectorAll('.card')].find(e => e.innerText.includes(` + quoted(title) + `))`
}

// Drag takes the element an expression gives with the pointer and lets go of it over the one a selector names.
func (p *tab) Drag(from, to string) {
	p.t.Helper()
	p.must(p.b.call(p.session, "Input.setInterceptDrags", map[string]any{"enabled": true}, nil))
	defer func() { _ = p.b.call(p.session, "Input.setInterceptDrags", map[string]any{"enabled": false}, nil) }()
	at := func(expression string) (x, y float64) {
		var box struct{ X, Y float64 }
		p.Eval(`(() => { const r = (`+expression+`).getBoundingClientRect(); return { X: r.x + r.width / 2, Y: r.y + Math.min(r.height / 2, 60) } })()`, &box)
		return box.X, box.Y
	}
	taken := make(chan map[string]any, 1)
	p.b.mu.Lock()
	hear := p.b.hear[p.session]
	p.b.hear[p.session] = func(method string, params json.RawMessage) {
		var started struct{ Data map[string]any }
		if method == "Input.dragIntercepted" && json.Unmarshal(params, &started) == nil {
			select {
			case taken <- started.Data:
			default:
			}
			return
		}
		hear(method, params)
	}
	p.b.mu.Unlock()
	defer func() { p.b.mu.Lock(); p.b.hear[p.session] = hear; p.b.mu.Unlock() }()
	x, y := at(from)
	mouse := func(kind string, x, y float64) {
		p.must(p.b.call(p.session, "Input.dispatchMouseEvent", map[string]any{"type": kind, "x": x, "y": y, "button": "left", "buttons": 1, "clickCount": 1}, nil))
	}
	mouse("mousePressed", x, y)
	mouse("mouseMoved", x+8, y+8)
	mouse("mouseMoved", x+16, y+12)
	var data map[string]any
	select {
	case data = <-taken:
	case <-time.After(patience):
		p.t.Fatal("The browser started no drag.")
	}
	p.Until("the card taken", `document.querySelector('.card.gap')`)
	tx, ty := at(`document.querySelector(` + quoted(to) + `)`)
	for _, kind := range []string{"dragEnter", "dragOver", "dragOver", "drop"} {
		p.must(p.b.call(p.session, "Input.dispatchDragEvent", map[string]any{"type": kind, "x": tx, "y": ty, "data": data}, nil))
	}
	mouse("mouseReleased", tx, ty)
}

// set changes a setting from the terminal.
func set(r *rig, key, value string) {
	r.t.Helper()
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: key, Value: value})
}
