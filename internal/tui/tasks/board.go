package tasks

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// opened marks the item of the page's history that is a card.
const opened = "card:"

// board is what the agent works on: the cards, who works on them now, what is wrong with them, and the boards there are.
var board = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	here := state.Use(c, ui.Here)
	at, turn := state.UseState(c, "cards")
	slug, choose := state.UseState(c, "")
	archived, shelve := state.UseState(c, false)
	over, open, shut := useLid[sheet](c)
	wanted, follow := state.UseState(c, "")
	shell.UseVisit(c, v, func(v shell.Visit) {
		words := strings.Fields(v.Argument)
		switch {
		case settingsform.Asked(v):
			turn(settingsform.ID)
		case len(words) == 0:
			turn("cards")
		case slices.Contains([]string{"workers", "warnings", "boards"}, words[0]):
			turn(words[0])
		case strings.HasPrefix(words[len(words)-1], "t_"): // A card, by its ID.
			turn("cards")
			here.Open(opened+words[len(words)-1], words[len(words)-1])
		case len(words) == 1:
			turn("cards")
			choose(words[0])
		}
	})
	tasks, rev := useTasks(c, slug, archived)
	d := desk{slug: slug, archived: archived, tasks: tasks, rev: rev, open: open, shut: shut, follow: follow, acts: useActs(c, tasks.Reload),
		show: func(id, title string) { here.Open(opened+id, flat(title)) }}
	now, _ := tasks.Value()
	id, shows := strings.CutPrefix(here.Item, opened)
	shell.UseCarry(c, func() shell.Carry { return shell.Carry{Argument: id, More: map[string]string{"board": now.GetBoard()}} })
	pick := func(slug string) { here.Come(); choose(slug); turn("cards") }

	var card, above element.Node
	if over != nil {
		above = element.Fragment(d.sheets(over.of)).Key(over.key)
	}
	if shows {
		card = cardPage(cardProps{desk: d, id: id}).Key(slug + "/" + id)
	}
	return element.Fragment(
		element.Activity(!shows, ui.Parts("Board", state.Bind(at, turn),
			ui.Part{ID: "cards", Label: "Cards", Content: cards(cardsProps{desk: d, wanted: wanted, away: shows, pick: pick, shelve: func() { shelve(!archived) }})},
			ui.Part{ID: "workers", Label: "Workers", Content: within(here, "workers", workers(d))},
			ui.Part{ID: "warnings", Label: "Warnings", Content: within(here, "warnings", warnings(d))},
			ui.Part{ID: "boards", Label: "Boards", Content: within(here, "boards", boards(boardsProps{d, pick}))},
			settingsform.Part("board", v))),
		card, above)
})

type cardsProps struct {
	desk
	wanted string            // The card to put the person on once the board has it.
	away   bool              // A card is open in place of the board.
	pick   func(slug string) // Shows another board.
	shelve func()            // Shows or hides the archive.
}

// cards is the board itself.
var cards = component.New(func(c *state.Ctx, p cardsProps) element.Node {
	here := state.Use(c, ui.Here)
	switching, change := state.UseState(c, false)
	query, ask := state.UseState(c, "")
	field := state.UseRef(c, component.TextHandle{})
	add := ui.Can("New card", "n", func() { p.open(sheet{kind: sheetNew}) })
	shelve := ui.Can("Archive", "h", p.shelve)
	if p.archived {
		shelve.Label = "Hide the archive"
	}
	page, less := []ui.Command{add, ui.Can("Another board", "b", func() { change(true) })}, []ui.Command{ui.Can("Start ready cards", "g", func() { p.open(sheet{kind: sheetStart}) }), shelve,
		ui.UseInBrowser(c, "More than one card", "w", "board", "")}
	find := ui.Can("Filter the cards", "/", func() { here.Claim(); field.Current.Focus() })
	ui.UseCommands(c, slices.Concat(page, less, []ui.Command{find})...)
	var others element.Node
	if switching {
		others = switcher(switcherProps{func() { change(false) }, p.pick})
	}
	return element.Fragment(ui.Show(p.tasks, func(now *kanbanv1.TasksResponse) element.Node {
		filter := component.Input(component.InputProps{TextField: component.TextField{Ref: field, Placeholder: "Filter cards", Field: component.Field[string]{
			Props: component.Props{Style: style.Style{Width: 24, FlexShrink: style.Off}}, Value: state.Bind(query, ask)}}})
		name := ui.Title(flat(cmp.Or(now.GetName(), now.GetBoard())), ui.Line, style.Style{MaxWidth: 28})
		if len(now.GetTasks()) == 0 {
			return ui.Page([]element.Node{name, ui.Buttons(false, append(page[1:], less...)...)},
				ui.Empty("No cards", "A card is a piece of work an agent does by itself. Say what has to be done and who works on it, and it starts.", add))
		}
		return ui.Page([]element.Node{name, filter, ui.Buttons(false, page...)}, waits(p.desk),
			lanes(lanesProps{cardsProps: p, now: now, query: query, clear: func() { ask("") }}), ui.Buttons(false, less...))
	}), others)
})

// waits says in the server's words why ready cards do not start, with what helps at once.
func waits(d desk) element.Node {
	now, _ := d.tasks.Value()
	loose := slices.ContainsFunc(now.GetTasks(), func(t *kanbanv1.Row) bool { return t.GetStatus() == statusReady && t.GetAssignee() == "" })
	idle := slices.ContainsFunc(now.GetTasks(), func(t *kanbanv1.Row) bool { return t.GetStatus() == statusReady && !t.GetLive() })
	why := append(slices.Clone(now.GetWaits()), some(now.GetStuck())...)
	if !idle || len(why) == 0 {
		return nil
	}
	return waiting(waitingProps{d, why, loose})
}

type waitingProps struct {
	d     desk
	why   []string
	loose bool // A ready card has no assignee.
}

var waiting = component.New(func(c *state.Ctx, p waitingProps) element.Node {
	here := state.Use(c, state.Use(c, link.Current).Server())
	var fix []ui.Command
	if p.loose && slices.Contains(p.d.assignees(), here.Profile) {
		fix = append(fix, ui.Do("Give unassigned cards to @"+here.Profile, "u", p.d.acts.stand, here.Profile))
	}
	ui.UseCommands(c, fix...)
	lines := make([]element.Node, len(p.why))
	for i, why := range p.why {
		lines[i] = ui.Status(ui.Attention, safe(why))
	}
	return component.Col(component.Props{FlexShrink: style.Off}, append(lines, ui.Buttons(false, fix...))...)
})

type lanesProps struct {
	cardsProps
	now   *kanbanv1.TasksResponse
	query string
	clear func()
}

// lanes shows the columns in the room there is.
func lanes(p lanesProps) element.Node {
	return component.Responsive(component.Props{Style: ui.Fill}, func(size style.Size) element.Node { return columns(columnsProps{p, size.W}) })
}

type columnsProps struct {
	lanesProps
	width int
}

// laneWidth is what a column needs for a card to read well, and laneGap what stands between two.
const laneWidth, laneGap = 30, 2

// spot is where the person is on the board. The card decides, wherever it goes. Without one, the column does.
type spot struct{ card, column string }

// columns draws the names of every column with how much each holds, and under them as many columns as fit, the person's among them.
var columns = component.New(func(c *state.Ctx, p columnsProps) element.Node {
	words := link.Words(c)
	at, stand := state.UseState(c, spot{})
	left := state.UseRef(c, map[string]string{}) // The card the person was on last, by column.
	first := state.UseRef(c, 0)                  // The first column on screen.
	keyboard := state.UseRef(c, holder{})
	asked := questions(c, p.desk, p.now)

	kept := strings.Fields(strings.ToLower(p.query))
	by := map[string][]*kanbanv1.Row{}
	for _, t := range p.now.GetTasks() {
		text := strings.ToLower(strings.Join([]string{t.GetTitle(), t.GetId(), t.GetAssignee(), t.GetProject(), t.GetBody()}, " "))
		if !slices.ContainsFunc(kept, func(word string) bool { return !strings.Contains(text, word) }) {
			by[t.GetStatus()] = append(by[t.GetStatus()], t)
		}
	}
	all := p.now.GetColumns()
	in := func(id string) (*kanbanv1.Row, string) {
		for status, rows := range by {
			for _, t := range rows {
				if t.GetId() == id {
					return t, status
				}
			}
		}
		return nil, ""
	}
	on, status := in(at.card)
	if on == nil {
		if status = at.column; status == "" || !slices.ContainsFunc(all, func(k *kanbanv1.Column) bool { return k.GetKey() == status }) {
			status = foremost(all, by)
		}
		if rows := by[status]; len(rows) > 0 {
			on = rows[0]
			if i := slices.IndexFunc(rows, func(t *kanbanv1.Row) bool { return t.GetId() == left.Current[status] }); i >= 0 {
				on = rows[i]
			}
		}
	}
	if on != nil {
		left.Current[status] = on.GetId()
	}
	state.UseEffect(c, func() state.Cleanup {
		if t, column := in(p.wanted); t != nil {
			stand(spot{t.GetId(), column})
			p.follow("")
		}
		return nil
	}, state.On(p.wanted, p.now))
	state.UseEffect(c, func() state.Cleanup {
		if on != nil && at.card != on.GetId() {
			stand(spot{on.GetId(), status}) // The person stays on the card, also when it moves by itself.
		}
		return nil
	}, state.On(on.GetId(), status))

	index := max(slices.IndexFunc(all, func(k *kanbanv1.Column) bool { return k.GetKey() == status }), 0)
	walk := func(by int) {
		if next := index + by; next >= 0 && next < len(all) {
			keyboard.Current.inside = true
			stand(spot{column: all[next].GetKey()})
		}
	}
	shift := func(by int) {
		for next := index + by; on != nil && next >= 0 && next < len(all); next += by {
			key := all[next].GetKey()
			ways := slices.DeleteFunc(slices.Clone(on.GetMoves()), func(m *kanbanv1.Move) bool { return m.GetTo() != key || m.GetTo() == on.GetStatus() })
			if len(ways) > 0 {
				p.take(of(on), ways)
				return
			}
		}
	}
	commands := []ui.Command{ui.Can("Column to the left", "left", func() { walk(-1) }), ui.Can("Column to the right", "right", func() { walk(1) })}
	if on != nil {
		commands = append(commands, p.commands(of(on))...)
		commands = append(commands, ui.Can("Move it to the left", "shift+left", func() { shift(-1) }), ui.Can("Move it to the right", "shift+right", func() { shift(1) }),
			ui.Can("More for the card", "x", func() { p.open(sheet{kind: sheetMore, task: of(on)}) }), ui.Can("Archive the card", "delete", func() { p.acts.remove.Run(cardOf(p.slug, on)) }))
	}
	ui.UseCommands(c, commands...)

	shown := visible(all, by, index, max((p.width+laneGap)/(laneWidth+laneGap), 1), first)
	names := make([]element.Node, len(all))
	for i, k := range all {
		names[i] = columnName(nameProps{k, len(by[k.GetKey()]), i == index, func() { walk(i - index) }}).Key(k.GetKey())
	}
	body := make([]element.Node, len(shown))
	for i, k := range shown {
		key, chosen := k.GetKey(), left.Current[k.GetKey()]
		body[i] = lane(laneProps{column: k, rows: by[key], asked: asked, here: key == status, chosen: chosen, words: words, keyboard: keyboard, away: p.away,
			stand: func(id string) { stand(spot{id, key}) }, open: func(t *kanbanv1.Row) { p.show(t.GetId(), t.GetTitle()) }}).Key(key)
	}
	if len(kept) > 0 && len(by) == 0 {
		return ui.Empty("No card fits the filter", "The filter looks at the title, the details, the assignee and the project.", ui.Can("Show every card", "", p.clear))
	}
	return component.Col(ui.Filling(component.Props{Gap: 1, OnFocus: func(*event.FocusEvent) { keyboard.Current.inside, keyboard.Current.lent = true, false },
		OnBlur: func(ev *event.FocusEvent) {
			// A list that went away gives the keyboard to nobody, and the next one takes it.
			keyboard.Current.inside = ev.RelatedTarget == nil || ev.CurrentTarget.Contains(ev.RelatedTarget)
			keyboard.Current.lent = ui.InDialog(ev.RelatedTarget)
		}}), component.Row(component.Props{ColumnGap: 2, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off, Role: "group", Label: "Columns"}, names...),
		component.Row(ui.Filling(component.Props{Gap: laneGap, AlignItems: style.Stretch}), body...))
})

// holder says where the keyboard is, seen from the board.
type holder struct {
	inside bool                 // On the board.
	lent   bool                 // In a dialog that opened from the board and gives it back.
	list   component.ListHandle // The list of the column the person is in.
}

// foremost is the column a person sees first: what waits on them, then what runs, then what is next.
func foremost(all []*kanbanv1.Column, by map[string][]*kanbanv1.Row) string {
	for _, status := range []string{statusBlocked, statusRunning, statusReady} {
		if len(by[status]) > 0 {
			return status
		}
	}
	for _, k := range all {
		if len(by[k.GetKey()]) > 0 {
			return k.GetKey()
		}
	}
	if len(all) == 0 {
		return ""
	}
	return all[0].GetKey()
}

// visible returns the columns that show side by side: those that hold cards and the person's, as many as fit, and empty ones when there is
// room for more. The first one stays in place for as long as the person's fits beside it.
func visible(all []*kanbanv1.Column, by map[string][]*kanbanv1.Row, index, fit int, first *state.RefObject[int]) []*kanbanv1.Column {
	var full []int
	for i, k := range all {
		if i == index || len(by[k.GetKey()]) > 0 {
			full = append(full, i)
		}
	}
	for by := 1; by < len(all) && len(full) < fit; by++ { // The empty ones next to the person's come first.
		for _, i := range []int{index + by, index - by} {
			if i >= 0 && i < len(all) && len(full) < fit && !slices.Contains(full, i) {
				full = append(full, i)
			}
		}
	}
	slices.Sort(full)
	at := slices.Index(full, index)
	from := min(first.Current, max(len(full)-fit, 0))
	from = min(max(from, at-fit+1), max(at, 0))
	first.Current = from
	var shown []*kanbanv1.Column
	for _, i := range full[from:min(from+fit, len(full))] {
		shown = append(shown, all[i])
	}
	return shown
}

type nameProps struct {
	column *kanbanv1.Column
	n      int
	here   bool
	turn   func()
}

// columnName is a column in the line over the board, which names every one of them at any width.
var columnName = component.New(func(c *state.Ctx, p nameProps) element.Node {
	text := p.column.GetLabel()
	if p.n > 0 {
		text += " " + strconv.Itoa(p.n)
	}
	name := ui.Quiet(text, ui.Line)
	if p.here {
		name = ui.Title(text, ui.Line, style.Style{Attrs: style.Bold, Underline: style.UnderlineSingle})
	}
	return component.Row(component.Props{FlexShrink: style.Off, OnClick: func(*event.MouseEvent) { p.turn() }}, name)
})

type laneProps struct {
	column   *kanbanv1.Column
	rows     []*kanbanv1.Row
	asked    map[string]string
	here     bool // The person is in this column.
	chosen   string
	words    *lang.Language
	keyboard *state.RefObject[holder]
	away     bool // A card is open in place of the board.
	stand    func(id string)
	open     func(*kanbanv1.Row)
}

// lane is one column with its cards.
var lane = component.New(func(c *state.Ctx, p laneProps) element.Node {
	list, trail := state.UseRef(c, component.ListHandle{}), state.Use(c, ui.Here)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if !p.here {
			return nil
		}
		k := &p.keyboard.Current
		if k.list = list.Current; k.inside || k.lent {
			// A dialog keeps the keyboard for now, and gives it to this list as it closes.
			if list.Current.Focus(); list.Current.State()&(style.Focused|style.FocusWithin) == 0 && trail.Owed != nil {
				trail.Owed(list.Current)
			}
		}
		return nil
	}, state.On(p.here, p.away))
	props := component.ListProps[*kanbanv1.Row]{RowHeight: func(*kanbanv1.Row, int) int { return 3 },
		Render: func(e component.Entry[*kanbanv1.Row]) element.Node {
			return face(p.words, e.Item, p.asked[e.Item.GetId()])
		}}
	props.Ref, props.Label, props.Items, props.Style = list, p.column.GetLabel(), p.rows, ui.Fill
	props.ItemKey, props.ItemText = (*kanbanv1.Row).GetId, func(t *kanbanv1.Row) string { return flat(t.GetTitle()) }
	chosen := ""
	if p.here {
		chosen = p.chosen
	} else {
		props.TabIndex = -1                                                         // Arrows lead to the other columns, so the board is one stop of the Tab key.
		props.OnFocus = func(*event.FocusEvent) { p.keyboard.Current.list.Focus() } // A dialog gave the keyboard back to where the card was before it moved.
	}
	props.Selected = state.Bind(chosen, p.stand)
	props.OnActivate = func(e component.Entry[*kanbanv1.Row]) { p.stand(e.Item.GetId()); p.open(e.Item) }
	var none, arrival element.Node
	if len(p.rows) == 0 {
		none = ui.Quiet("Nothing here")
	}
	if p.here {
		arrival = arrive(list)
	}
	return component.Col(ui.Filling(component.Props{Role: "group", Label: p.column.GetLabel() + " column", MaxWidth: 64}), ui.Heading(p.column.GetLabel(), ui.Line), none, component.List(props), arrival)
})

// arrive puts a person who comes to the page on a list.
var arrive = component.New(func(c *state.Ctx, list *state.RefObject[component.ListHandle]) element.Node {
	ui.UseArrival(c, func() ui.Target { return list.Current })
	return nil
})

// questions is a hook that reads what each card that waits for an answer asks. The board lists such cards without their question.
func questions(c *state.Ctx, d desk, now *kanbanv1.TasksResponse) map[string]string {
	var ids []string
	for _, t := range now.GetTasks() {
		if (t.GetStatus() == statusBlocked || t.GetBlockKind() != "" && t.GetStatus() == statusTriage) && len(ids) < 30 {
			ids = append(ids, t.GetId())
		}
	}
	asked := link.Load(c, func(ctx context.Context, conn link.Conn) (map[string]string, error) {
		all := map[string]string{}
		for _, id := range ids {
			t, err := kanbanv1connect.NewKanbanServiceClient(conn).Task(ctx, &kanbanv1.TaskRequest{Board: d.slug, Id: id})
			if err != nil {
				return nil, err
			}
			all[id] = question(t)
		}
		return all, nil
	}, d.slug, strings.Join(ids, " "))
	useAgain(c, d.rev, asked.Reload)
	all, _ := asked.Value()
	return all
}

// question is why a card was blocked, as the one who blocked it said.
func question(t *kanbanv1.TaskResponse) string {
	for _, run := range slices.Backward(t.GetRuns()) {
		if run.GetOutcome() == statusBlocked {
			return strings.TrimSpace(cmp.Or(run.GetSummary(), run.GetError()))
		}
	}
	return ""
}

// blocks are the words for why a card is blocked, by the kinds the board has.
var blocks = map[string]string{needsInput: "Needs an answer", "dependency": "Waits for another card", "capability": "Needs somebody able to do it", "transient": "Failed for a while"}

// standing says how a card is doing.
func standing(words *lang.Language, t *kanbanv1.Row) (ui.State, string) {
	switch t.GetStatus() {
	case statusRunning:
		if !t.GetLive() {
			return ui.Attention, "Nobody works on it right now"
		}
		if t.GetStarted() == nil {
			return ui.Working, "Works"
		}
		return ui.Working, "Works for " + words.Span(time.Since(t.GetStarted().AsTime()).Round(time.Second))
	case statusBlocked:
		return ui.Attention, cmp.Or(blocks[t.GetBlockKind()], "Blocked")
	case statusReady:
		if t.GetAssignee() == "" {
			return ui.Attention, "Nobody works on it"
		}
		if t.GetFailures() > 0 {
			return ui.Attention, counted(words, int(t.GetFailures()), "attempt failed", "attempts failed")
		}
		return ui.Plain, "Ready"
	case statusScheduled:
		if t.GetUntil() == nil {
			return ui.Off, "Waits until somebody unblocks it"
		}
		return ui.Off, "Wakes " + words.When(t.GetUntil().AsTime().Local())
	case statusTodo:
		if n := int(t.GetParents()); n > 0 {
			return ui.Off, "Waits for " + counted(words, n, "card", "cards")
		}
		return ui.Off, ""
	case statusTriage:
		return ui.Off, blocks[t.GetBlockKind()]
	case statusDone:
		return ui.Good, "Done " + ago(words, t.GetCompleted())
	case statusArchived:
		return ui.Off, "Archived"
	}
	return ui.Plain, ""
}

// face is a card on the board: what it is, who has it, and what it waits for.
func face(words *lang.Language, t *kanbanv1.Row, asks string) element.Node {
	at, word := standing(words, t)
	who := "no assignee"
	if t.GetAssignee() != "" {
		who = "@" + flat(t.GetAssignee())
	}
	about := []string{who}
	if t.GetPriority() != 0 {
		about = append(about, "P"+strconv.Itoa(int(t.GetPriority())))
	}
	about = append(about, some(flat(t.GetProject()), ago(words, t.GetCreated()))...)
	if asks != "" {
		word = flat(asks)
	}
	var how element.Node
	if word != "" && word != "Ready" {
		how = component.Text(word, style.Style{MaxHeight: 2})
	}
	return component.Row(ui.Filling(component.Props{Gap: 1}), ui.Mark(at), component.Col(component.Props{Style: ui.Fill},
		component.Text(flat(t.GetTitle()), style.Style{MaxHeight: 2, Attrs: style.Bold}), ui.Quiet(strings.Join(about, " · "), ui.Line), how))
}

type switcherProps struct {
	shut func()
	pick func(slug string)
}

// switcher offers the other boards.
var switcher = component.New(func(c *state.Ctx, p switcherProps) element.Node {
	words := link.Words(c)
	all := useBoards(c, false)
	return frame("Boards", p.shut, ui.Show(all, func(all *kanbanv1.BoardsResponse) element.Node {
		var boards []offer
		for _, b := range all.GetBoards() {
			about := counted(words, int(b.GetTotal()), "card", "cards")
			if b.GetCurrent() {
				about += ", the one in use"
			}
			boards = append(boards, offer{cmp.Or(flat(b.GetName()), b.GetSlug()), about, func() { p.pick(b.GetSlug()) }})
		}
		return offers(menuProps{"Boards", boards, p.shut})
	}))
})
