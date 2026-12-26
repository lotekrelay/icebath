package views

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// The sizes of what the view reads at once: timeline entries per call, the call limit for reading the timeline, conversation messages
// per read, stored rows per call, and the characters of a tool result shown before it is expanded.
const (
	historyTimeline = 500
	historyCalls    = 20
	historyMessages = 60
	historyRows     = 100
	historyPreview  = 1200
)

// historyView is the view that lists the user's messages in the shown session and its continuations. It reads the conversation from
// any of them, takes one back, branches from it or edits it.
func historyView() View {
	return View{
		Target: "history", Also: []string{"timeline"}, Title: "Your messages",
		About: "Read the conversation from any of your messages, take one back, branch from it or edit it", Group: GroupSession,
		Words:  "history rewind undo timeline prompts edit branch fork clone jump recap",
		Render: func(open Open) m.Node { return historyPage(open) },
	}
}

// historyAt returns the time in a timestamp, and the zero time when the timestamp is nil.
func historyAt(at *timestamppb.Timestamp) time.Time {
	return kit.At(at)
}

// historyWhen says the date and time in a timestamp, and nothing when the timestamp is nil.
func historyWhen(w *lang.Language, at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return w.When(kit.At(at))
}

// historyEntry is one row in the view: the session as a whole when entry is nil, or one of the user's messages.
type historyEntry struct {
	// entry is the message's timeline entry, and prompt what its session's prompts add to it, nil when they add nothing
	entry  *sessionsv1.TimelineEntry
	prompt *sessionsv1.Prompt
	// place is the message's /rewind number among the user's messages in the shown session, and 0 when the message is in an earlier part
	place int
	// later counts the user's messages after it in the shown session
	later int
	// next is when the user's next message was sent, the zero time for the newest
	next time.Time
}

// key tells the row from every other row.
func (e historyEntry) key() string {
	if e.entry == nil {
		return "session"
	}
	return e.entry.GetSessionId() + ":" + strconv.FormatInt(e.entry.GetMessage(), 10)
}

// historyTurn is what the view read about one of the user's messages: what its turn did and the conversation from that message onward.
type historyTurn struct {
	// key identifies the row that asked for this read
	key string
	// visit sums up the turn, and jump is the conversation from the user's message onward
	visit *agentv1.VisitResponse
	jump  *sessionsv1.JumpResponse
}

// historyRead is what the view reads about the conversation: the user's messages oldest first, and the sessions where compression
// continued it.
type historyRead struct {
	// entries are the user's messages, oldest first
	entries []historyEntry
	// lineage lists the conversation's sessions oldest first, and total counts the user's messages across them
	lineage []string
	total   int
}

// historyAsked is the request in the argument to /history, /rewind or /undo.
type historyAsked struct {
	// place is the message to choose, counted from the oldest as /rewind counts them
	place int
	// clone branches from the message, and text edits it into this text
	clone bool
	text  string
}

// historyParse reads the argument given to /rewind ("N", "N new text", "clone N") or /undo ("n").
func historyParse(argument string) historyAsked {
	words := strings.Fields(argument)
	asked := historyAsked{}
	if len(words) > 0 && strings.EqualFold(words[0], "clone") {
		asked.clone, words = true, words[1:]
	}
	if len(words) == 0 {
		return asked
	}
	if n, err := strconv.Atoi(words[0]); err == nil && n > 0 {
		asked.place = n
		head := strings.TrimSpace(argument)
		if !asked.clone {
			_, rest, _ := strings.Cut(head, " ")
			asked.text = strings.TrimSpace(rest)
		}
	}
	return asked
}

// historyPage lists the user's messages in the shown session and its continuations, and reads, takes back, branches and edits them.
var historyPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	link := kit.UseLink(c)
	asked := m.UseMemo(c, func() historyAsked { return historyParse(open.Argument) }, open.Argument)
	id := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	busy := m.UseStoreSelect(c, app.Shown, func(s core.Shown) bool { return s.Busy() })
	title := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string {
		if s.T == nil {
			return ""
		}
		return s.T.Title()
	})
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (historyRead, error) {
		if id == "" {
			return historyRead{}, nil
		}
		return historyList(ctx, sessionsv1connect.NewSessionServiceClient(conn), id)
	}, nil, id, busy)
	visited := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.VisitResponse, error) {
		if id == "" {
			return nil, nil
		}
		return agentv1connect.NewAgentServiceClient(conn).Visit(ctx, &agentv1.VisitRequest{SessionId: id})
	}, nil, id, busy)
	recapped := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.RecapResponse, error) {
		if id == "" {
			return nil, nil
		}
		return sessionsv1connect.NewSessionServiceClient(conn).Recap(ctx, &sessionsv1.RecapRequest{Id: id})
	}, nil, id, busy)
	chosen, setChosen := m.UseState(c, historyEntry{})
	// whole reads the full stored session only once the user chooses its row, since the answer includes every message.
	onSession, setOnSession := m.UseState(c, false)
	whole := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.GetResponse, error) {
		if id == "" || !onSession {
			return nil, nil
		}
		return sessionsv1connect.NewSessionServiceClient(conn).Get(ctx, &sessionsv1.GetRequest{Id: id})
	}, nil, id, onSession, busy)
	continued := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.ContinueResponse, error) {
		if id != "" {
			return nil, nil
		}
		folder := ""
		if link.Reach.Local || link.Reach.Server == "" {
			folder = app.Folder
		}
		return sessionsv1connect.NewSessionServiceClient(conn).Continue(ctx, &sessionsv1.ContinueRequest{Folder: folder})
	}, nil, id)
	turn := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (historyTurn, error) {
		if chosen.entry == nil {
			return historyTurn{}, nil
		}
		key := chosen.key()
		request := &agentv1.VisitRequest{SessionId: id, Since: chosen.entry.GetTime()}
		if !chosen.next.IsZero() {
			request.Until = timestamppb.New(chosen.next)
		}
		visit, err := agentv1connect.NewAgentServiceClient(conn).Visit(ctx, request)
		if err != nil {
			return historyTurn{}, err
		}
		jump, err := sessionsv1connect.NewSessionServiceClient(conn).Jump(ctx, &sessionsv1.JumpRequest{Id: id, Message: chosen.entry.GetMessage(),
			Limit: 16, ToolPreviewChars: historyPreview})
		return historyTurn{key: key, visit: visit, jump: jump}, err
	}, nil, id, chosen.key())
	acted := m.UseRef(c, false)

	read := listed.Value
	reload := func() {
		listed.Reload()
		visited.Reload()
		recapped.Reload()
	}
	text := func(item historyEntry) string {
		if item.prompt.GetText() != "" {
			return item.prompt.GetText()
		}
		for _, message := range turn.Value.jump.GetMessages() {
			if message.GetId() == item.entry.GetMessage() {
				return cmp.Or(message.GetShown(), message.GetText())
			}
		}
		return item.entry.GetPreview()
	}
	reader := func(anchor int64, heading string) {
		nav.Ask(func(close func()) m.Node {
			return historyReader(historyReaderProps{session: id, anchor: anchor, title: heading, close: close})
		})
	}
	told := func(hint *agentv1.UndoHint, removed uint32) {
		said := w.N(removed, "%d message left the session.", "%d messages left the session.", removed)
		if hint.GetText() != "" {
			said += " " + hint.GetText()
		}
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Messages"), Text: said, Key: "history"})
	}
	edit := func(item historyEntry, draft string) {
		message := item.entry.GetMessage()
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Edit and send again"), Action: w.T("Send"), Close: close,
				About:  w.T("Your message and everything after it leave the session, and the new text is sent in its place."),
				Fields: []kit.Field{{Key: "text", Label: w.T("Message"), Kind: kit.FieldLong, Value: draft, Needed: true}},
				Submit: func(ctx context.Context, values map[string]string) error {
					edited, err := core.Call(app, func(_ context.Context, conn core.Conn) (*agentv1.EditResponse, error) {
						return agentv1connect.NewAgentServiceClient(conn).Edit(ctx, &agentv1.EditRequest{SessionId: id, MessageId: message,
							Text: strings.TrimSpace(values["text"]), RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					if hint := edited.GetUndoHint(); hint.GetText() != "" {
						app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Messages"), Text: hint.GetText(), Key: "history"})
					}
					reload()
					nav.Home()
					return nil
				},
			})
		})
	}
	takeBack := func(item historyEntry) {
		message, draft := item.entry.GetMessage(), text(item)
		about := w.T("This message and the replies to it leave the session, and its text comes back to the message field, ready to change and send.")
		if item.later > 0 {
			about += " " + w.N(item.later, "Your %d later message goes too.", "Your %d later messages go too.", item.later)
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Take back this message?"), Detail: kit.OneLine(item.entry.GetPreview()), About: about,
				Danger: true, Action: w.T("Take back"), Close: close,
				Run: func(ctx context.Context) error {
					edited, err := core.Call(app, func(_ context.Context, conn core.Conn) (*agentv1.EditResponse, error) {
						return agentv1connect.NewAgentServiceClient(conn).Edit(ctx, &agentv1.EditRequest{SessionId: id, MessageId: message,
							RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					told(edited.GetUndoHint(), edited.GetRemoved())
					reload()
					nav.Compose(draft)
					return nil
				}})
		})
	}
	branch := func(item historyEntry) {
		segment, message := item.entry.GetSessionId(), item.entry.GetMessage()
		run.Do(w.As("verb", "Branch"), func(ctx context.Context, _ core.Conn) error {
			session, err := app.Stored(ctx, segment)
			if err != nil {
				return err
			}
			return app.Branch(ctx, session, message)
		}, nav.Home)
	}
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !listed.Ready || asked.place == 0 {
			return nil
		}
		acted.Current = true
		item, found := historyPlace(read.entries, asked.place)
		if !found {
			return nil
		}
		switch {
		case asked.clone:
			branch(item)
		case asked.text != "" && !item.prompt.GetMedia():
			edit(item, asked.text)
		}
		return nil
	}, listed.Ready)

	page := kit.PageProps{
		Title: w.T("Your messages"), Close: open.Close, Busy: listed.Loading && listed.Ready || run.Busy,
		Note:    cmp.Or(kit.OneLine(title), kit.OneLine(visited.Value.GetTitle())),
		Actions: []kit.Action{{Key: "R", Title: w.T("refresh"), Run: reload}},
	}
	// The session's own row reads the whole session with enter and o, and every other row leaves o to the page.
	if chosen.entry != nil || id == "" {
		page.Actions = append([]kit.Action{{Key: "o", Title: w.T("read whole session"), Off: off(id == "", w.T("Open a session first.")),
			Run: func() { reader(0, w.T("The whole session")) }}}, page.Actions...)
	}
	if id == "" {
		empty := kit.EmptyProps{Title: w.T("No session yet"),
			About:  w.T("Your messages show here once you send the first one, so you can read on from any of them, take one back or branch."),
			Action: &kit.Action{Title: w.T("Write a message"), Run: nav.Home}}
		if last := continued.Value.GetSession(); last.GetId() != "" {
			sid := last.GetId()
			empty.Title = w.T("No session is open")
			empty.About = w.T("Your messages show here for the session the window shows. The newest session in this folder, \"%s\", was last used %s.",
				kit.OneLine(cmp.Or(last.GetTitle(), last.GetPreview(), w.T("Untitled"))), kit.Since(w, historyAt(last.GetUpdated())))
			empty.Action = &kit.Action{Title: w.T("Continue that session"), Run: func() { nav.Session(sid) }}
		}
		return kit.Page(page, kit.Empty(empty))
	}
	if !listed.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: listed.Problem == "", Problem: listed.Problem}))
	}
	items := append([]historyEntry{{}}, read.entries...)
	choose := ""
	if n := len(read.entries); n > 0 {
		choose = read.entries[n-1].key()
	}
	if item, found := historyPlace(read.entries, asked.place); found {
		choose = item.key()
	}
	return kit.Browse(kit.BrowseProps[historyEntry]{
		Page: page, ID: "history", Items: items, Choose: choose, Wide: true,
		Chosen: func(item historyEntry) {
			setChosen(item)
			setOnSession(item.entry == nil)
		},
		Row: func(item historyEntry) kit.Row {
			if item.entry == nil {
				return kit.Row{Key: item.key(), Title: w.T("This session"), Plain: true,
					Note: w.N(read.total, "%d message from you", "%d messages from you", read.total)}
			}
			entry := item.entry
			at := historyAt(entry.GetTime())
			row := kit.Row{Key: item.key(), Title: kit.OneLine(cmp.Or(entry.GetPreview(), w.T("A message without text"))), Note: w.Clock(at),
				Group: kit.Day(w, at), Plain: true}
			switch {
			case entry.GetSummary():
				row.Title, row.Badge, row.Dim = w.T("What compression summed up"), w.T("summary"), true
			case item.place > 0:
				row.Badge = "#" + strconv.Itoa(item.place)
			default:
				row.Badge, row.Dim = w.T("earlier part"), true
			}
			return row
		},
		Detail: func(item historyEntry) m.Node {
			if item.entry == nil {
				return historySession(th, w, historyWhole{visit: visited.Value, recap: recapped.Value, got: whole.Value, read: read,
					problem: cmp.Or(recapped.Problem, whole.Problem)})
			}
			entry := item.entry
			at := historyAt(entry.GetTime())
			heading := w.T("Your message %d", item.place)
			switch {
			case entry.GetSummary():
				heading = w.T("What compression summed up")
			case item.place == 0:
				heading = w.T("Your message from an earlier part")
			}
			fresh := turn.Value.key == item.key() && !turn.Loading
			var reply m.Node
			if fresh {
				for _, message := range turn.Value.jump.GetMessages() {
					if message.GetRole() == sessionsv1.Role_ROLE_ASSISTANT && strings.TrimSpace(cmp.Or(message.GetShown(), message.GetText())) != "" {
						reply = kit.Prose(historyCut(cmp.Or(message.GetShown(), message.GetText()), historyPreview))
						break
					}
				}
			}
			images := ""
			if item.prompt.GetMedia() {
				images = w.T("Yes")
			}
			part := ""
			if item.place == 0 && !entry.GetSummary() {
				part = w.T("An earlier part that compression continued")
			}
			message := []kit.Fact{
				{Name: w.T("Has images"), Value: images},
				{Name: w.As("segment", "Part"), Value: part},
				{Name: w.T("Your later messages"), Value: historyLater(w, item.later)},
			}
			var spent []kit.Fact
			if fresh {
				spent = historyDid(w, turn.Value.visit)
			}
			// The message's sheet and the turn's sheet share one name column, so their values line up.
			width := kit.FactsWidth(message, spent)
			var did m.Node
			switch {
			case turn.Problem != "" && !turn.Loading:
				did = m.Text(turn.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
			case fresh:
				did = kit.FactsWide(spent, width)
			default:
				did = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, heading, strings.TrimSpace(historyWhen(w, entry.GetTime())+"  "+kit.Since(w, at))),
				m.Text(kit.Clean(historyCut(text(item), 4000)), m.NewStyle().WPct(100).FGColor(th.FGHighlight).WrapMode(m.WrapWord)),
				trajectoryFacts(message, width),
				kit.Part(th, w.T("This turn"), did),
				kit.Part(th, w.T("The reply"), reply),
			)
		},
		Actions: func(item historyEntry) []kit.Action {
			if item.entry == nil {
				resume := visited.Value.GetResume()
				return []kit.Action{
					{Key: "enter", Also: []string{"o"}, Title: w.T("read whole session"), Main: true, Run: func() { reader(0, w.T("The whole session")) }},
					{Key: "c", Title: w.T("copy resume command"), Off: off(resume == "", w.T("The server did not give a command that resumes the session.")),
						Run: func() { clip.Copy(resume) }},
				}
			}
			entry := item.entry
			earlier := off(item.place == 0, w.T("This message is in a part of the conversation that compression summed up. Branch from it instead."))
			replying := off(busy, w.T("Wait until the reply ends."))
			summary := off(entry.GetSummary(), w.T("A summary is not a message you sent."))
			return []kit.Action{
				{Key: "enter", Title: w.T("read from here"), Main: true, Run: func() { reader(entry.GetMessage(), kit.OneLine(entry.GetPreview())) }},
				{Key: "e", Title: w.T("edit"), Off: cmp.Or(summary, earlier, replying,
					off(item.prompt.GetMedia(), w.T("This message has images, which text cannot replace. Branch from it instead."))),
					Run: func() { edit(item, text(item)) }},
				{Key: "b", Title: w.T("branch"), Off: summary, Run: func() { branch(item) }},
				{Key: "d", Title: w.T("take back"), Danger: true, Off: cmp.Or(summary, earlier, replying), Run: func() { takeBack(item) }},
				{Key: "c", Title: w.T("copy"), Run: func() { clip.Copy(text(item)) }},
			}
		},
	})
})

// historyList reads the user's messages across the session id and its continuations, the session's prompts, and the conversation's
// sessions.
func historyList(ctx context.Context, service sessionsv1connect.SessionServiceClient, id string) (historyRead, error) {
	var timeline []*sessionsv1.TimelineEntry
	total, after := 0, int64(0)
	for range historyCalls {
		answer, err := service.Timeline(ctx, &sessionsv1.TimelineRequest{Id: id, Limit: historyTimeline, After: after})
		if err != nil {
			return historyRead{}, err
		}
		timeline = append(timeline, answer.GetEntries()...)
		total = int(answer.GetTotal())
		if !answer.GetMore() || answer.GetNext() == 0 {
			break
		}
		after = answer.GetNext()
	}
	prompts, err := service.Prompts(ctx, &sessionsv1.PromptsRequest{Id: id, Limit: historyTimeline})
	if err != nil {
		return historyRead{}, err
	}
	resolved, err := service.Resolve(ctx, &sessionsv1.ResolveRequest{Ref: id, Lineage: true})
	if err != nil {
		return historyRead{}, err
	}
	byID := make(map[int64]*sessionsv1.Prompt, len(prompts.GetPrompts()))
	for _, prompt := range prompts.GetPrompts() {
		byID[prompt.GetId()] = prompt
	}
	entries := make([]historyEntry, 0, len(timeline))
	place := 0
	for _, entry := range timeline {
		item := historyEntry{entry: entry, prompt: byID[entry.GetMessage()]}
		if entry.GetSessionId() == id && !entry.GetSummary() {
			place++
			item.place = place
		}
		entries = append(entries, item)
	}
	next := time.Time{}
	for n := len(entries) - 1; n >= 0; n-- {
		entries[n].next = next
		if !entries[n].entry.GetSummary() {
			next = historyAt(entries[n].entry.GetTime())
		}
		if entries[n].place > 0 {
			entries[n].later = place - entries[n].place
		}
	}
	return historyRead{entries: entries, lineage: resolved.GetLineage(), total: max(total, place)}, nil
}

// historyPlace returns the user's message place numbers in the shown session, as /rewind numbers them.
func historyPlace(entries []historyEntry, place int) (historyEntry, bool) {
	if place <= 0 {
		return historyEntry{}, false
	}
	for _, item := range entries {
		if item.place == place {
			return item, true
		}
	}
	return historyEntry{}, false
}

// historyCount says a count, and nothing when it is zero.
func historyCount(w *lang.Language, n int32) string {
	if n <= 0 {
		return ""
	}
	return w.Number(n)
}

// historyDid returns what a span's replies did, as facts: how long they took, the tools they called, the files and lines they
// changed, and the tokens and cost they used.
func historyDid(w *lang.Language, visit *agentv1.VisitResponse) []kit.Fact {
	lines := ""
	if visit.GetLinesAdded()+visit.GetLinesRemoved() > 0 {
		lines = w.T("%d added, %d removed", visit.GetLinesAdded(), visit.GetLinesRemoved())
	}
	took := ""
	if ms := visit.GetDurationMs(); ms > 0 {
		took = kit.Took(time.Duration(ms) * time.Millisecond)
	}
	usage := visit.GetUsage()
	tokens := ""
	if usage.GetInput()+usage.GetOutput() > 0 {
		tokens = w.T("%s in, %s out", kit.Short(usage.GetInput()), kit.Short(usage.GetOutput()))
	}
	return []kit.Fact{
		{Name: w.T("Took"), Value: took},
		{Name: w.T("Tool calls"), Value: historyCount(w, visit.GetToolCalls())},
		{Name: w.T("Files edited"), Value: historyCount(w, visit.GetFilesEdited())},
		{Name: w.T("Lines"), Value: lines},
		{Name: w.T("Tokens"), Value: tokens},
		{Name: w.T("Cost"), Value: kit.Cost(max(usage.GetActualCost(), usage.GetEstimatedCost()))},
	}
}

// historyStamp says when a message in a reader was sent: the time of day for a message from today, and the date and time otherwise.
func historyStamp(w *lang.Language, at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	if now, when := time.Now(), kit.At(at); now.YearDay() == when.YearDay() && now.Year() == when.Year() {
		return w.Clock(when)
	}
	return w.When(kit.At(at))
}

// historyLater says how many of the user's messages follow one, and nothing when none do.
func historyLater(w *lang.Language, later int) string {
	if later <= 0 {
		return ""
	}
	return w.Number(later)
}

// historyCut returns text cut to at most limit characters, since the conversation reader shows the full text.
func historyCut(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return strings.TrimRight(string(runes[:limit]), " \n")
}

// historyWhole is what the view read about the whole session.
type historyWhole struct {
	// visit sums up the whole session, recap sums up its recent turns, and got is the full stored session
	visit *agentv1.VisitResponse
	recap *sessionsv1.RecapResponse
	got   *sessionsv1.GetResponse
	// read is the user's messages and the parts of the conversation
	read historyRead
	// problem says why a part of it could not be read
	problem string
}

// historySession draws the session as a whole: what happened in it, where it runs and with which model, what its helpers cost, what
// it did lately, and the parts compression continued it in.
func historySession(th m.Theme, w *lang.Language, held historyWhole) m.Node {
	visit, recap, read, problem := held.visit, held.recap, held.read, held.problem
	session := held.got.GetSession()
	helpers := session.GetHelpers()
	costs := make([]string, 0, len(helpers))
	for _, name := range slices.Sorted(maps.Keys(helpers)) {
		spent := helpers[name]
		line := w.T("%s: %s tokens", name, kit.Short(spent.GetInput()+spent.GetOutput()))
		if cost := kit.Cost(max(spent.GetActualCost(), spent.GetEstimatedCost())); cost != "" {
			line = w.T("%s, %s", line, cost)
		}
		costs = append(costs, line)
	}
	started := ""
	if at := historyAt(session.GetCreated()); !at.IsZero() {
		started = w.When(at)
	}
	tools := make([]string, 0, len(recap.GetTools()))
	for _, tool := range recap.GetTools() {
		tools = append(tools, w.T("%s, %s", tool.GetName(), w.N(tool.GetCalls(), "%d call", "%d calls", tool.GetCalls())))
	}
	parts := ""
	if n := len(read.lineage); n > 1 {
		parts = w.N(n, "%d part", "%d parts, since compression continued it", n)
	}
	var said m.Node
	if problem != "" {
		said = m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	}
	facts := append([]kit.Fact{
		{Name: w.T("Messages"), Value: historyCount(w, visit.GetMessages())},
		{Name: w.T("From you"), Value: historyCount(w, visit.GetFromYou())},
	}, historyDid(w, visit)...)
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.OneLine(cmp.Or(visit.GetTitle(), recap.GetTitle(), w.T("This session"))), kit.OneLine(visit.GetLine())),
		kit.Facts(append(facts, []kit.Fact{
			{Name: w.T("Parts"), Value: parts},
			{Name: w.T("Started"), Value: started},
			{Name: w.T("Model"), Value: session.GetModel(), Code: true},
			{Name: w.T("Provider"), Value: session.GetProvider()},
			{Name: w.T("Account"), Value: session.GetAccount()},
			{Name: w.T("Folder"), Value: kit.Tilde(session.GetDirectory()), Code: true},
			{Name: w.T("Worktree"), Value: kit.Tilde(session.GetWorktree().GetPath()), Code: true},
			{Name: w.T("Branch"), Value: session.GetGitBranch(), Code: true},
			{Name: w.T("Came from"), Value: cmp.Or(session.GetSourceTitle(), session.GetSource())},
			{Name: w.T("Approvals"), Value: session.GetApprovalMode()},
			{Name: w.T("Resume with"), Value: visit.GetResume(), Code: true},
		}...)),
		kit.Part(th, w.T("Helpers beside the replies"), kit.Items(th, core.ToneInfo, costs...)),
		kit.Part(th, w.T("Last asked"), kit.Quiet(th, recap.GetLastAsk())),
		kit.Part(th, w.T("Last replied"), kit.Quiet(th, recap.GetLastReply())),
		kit.Part(th, w.T("Tools used lately"), kit.Items(th, core.ToneInfo, tools...)),
		kit.Part(th, w.T("Files touched lately"), kit.Items(th, core.ToneInfo, recap.GetFiles()...)),
		said,
	)
}

// historyReaderProps configure a conversation reader.
type historyReaderProps struct {
	// session is the shown session, and anchor the message the reader starts at. With no anchor it reads the stored record, newest first
	session string
	anchor  int64
	// title says what the reader shows, and close closes it
	title string
	close func()
}

// historyReader reads the conversation onward from one of the user's messages, loading the messages before and after it when the user
// asks for them, or reads the session's stored record back from its newest row, including compaction handoffs. It shows a tool result
// in full when the user asks.
var historyReader = m.Component(func(c *m.Ctx, p historyReaderProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	messages, setMessages := m.UseUpdater(c, []*sessionsv1.Message(nil))
	older, setOlder := m.UseState(c, "")
	newer, setNewer := m.UseState(c, -1)
	busy, setBusy := m.UseState(c, true)
	problem, setProblem := m.UseState(c, "")
	stored := p.anchor == 0
	service := func() (sessionsv1connect.SessionServiceClient, error) {
		conn, err := app.Conn()
		if err != nil {
			return nil, err
		}
		return sessionsv1connect.NewSessionServiceClient(conn), nil
	}
	fail := func(err error) {
		setBusy(false)
		setProblem(app.Say(err))
	}
	life := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		go func() {
			client, err := service()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				fail(err)
				return
			}
			if stored {
				answer, err := client.Stored(ctx, &sessionsv1.StoredRequest{Id: p.session, Latest: true, Limit: historyRows})
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					fail(err)
					return
				}
				setMessages(func([]*sessionsv1.Message) []*sessionsv1.Message { return answer.GetMessages() })
				if answer.GetHasMore() {
					setOlder(answer.GetNextCursor())
				}
				setBusy(false)
				return
			}
			answer, err := client.Jump(ctx, &sessionsv1.JumpRequest{Id: p.session, Message: p.anchor, Limit: historyMessages,
				ToolPreviewChars: historyPreview})
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				fail(err)
				return
			}
			if !answer.GetFound() {
				fail(errors.New(w.T("This message is no longer in the session.")))
				return
			}
			setMessages(func([]*sessionsv1.Message) []*sessionsv1.Message { return answer.GetMessages() })
			if answer.GetHasOlder() {
				setOlder(answer.GetNextCursor())
			}
			if answer.GetHasNewer() {
				setNewer(int(answer.GetOffset() + answer.GetReturned()))
			}
			setBusy(false)
		}()
		return cancel
	}, m.OnMount)

	more := func(back bool) {
		if busy {
			return
		}
		ctx := life.Current
		if ctx == nil {
			ctx = app.Context()
		}
		setBusy(true)
		setProblem("")
		cursor, offset := older, newer
		go func() {
			client, err := service()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				fail(err)
				return
			}
			switch {
			case back && stored:
				answer, err := client.Stored(ctx, &sessionsv1.StoredRequest{Id: p.session, Latest: true, Cursor: cursor, Limit: historyRows})
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					fail(err)
					return
				}
				setMessages(func(held []*sessionsv1.Message) []*sessionsv1.Message {
					return append(slices.Clone(answer.GetMessages()), held...)
				})
				setOlder("")
				if answer.GetHasMore() {
					setOlder(answer.GetNextCursor())
				}
			case back:
				answer, err := client.Page(ctx, &sessionsv1.PageRequest{Id: p.session, View: "display", Latest: true, Before: cursor,
					IncludeLineage: true, Limit: new(int32(historyMessages)), ToolPreviewChars: historyPreview})
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					fail(err)
					return
				}
				setMessages(func(held []*sessionsv1.Message) []*sessionsv1.Message {
					return append(slices.Clone(answer.GetMessages()), held...)
				})
				setOlder("")
				if answer.GetHasMore() {
					setOlder(answer.GetNextCursor())
				}
			default:
				answer, err := client.Page(ctx, &sessionsv1.PageRequest{Id: p.session, View: "display", Offset: int32(offset),
					IncludeLineage: true, Limit: new(int32(historyMessages)), ToolPreviewChars: historyPreview})
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					fail(err)
					return
				}
				setMessages(func(held []*sessionsv1.Message) []*sessionsv1.Message {
					return append(slices.Clone(held), answer.GetMessages()...)
				})
				setNewer(-1)
				if answer.GetHasMore() {
					setNewer(offset + len(answer.GetMessages()))
				}
			}
			setBusy(false)
		}()
	}
	expand := func(message int64) {
		ctx := life.Current
		if ctx == nil {
			ctx = app.Context()
		}
		go func() {
			client, err := service()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setProblem(app.Say(err))
				return
			}
			answer, err := client.Expand(ctx, &sessionsv1.ExpandRequest{Id: p.session, Message: message, Lineage: true})
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setProblem(app.Say(err))
				return
			}
			whole := answer.GetMessage()
			if whole == nil {
				setProblem(w.T("This message can no longer be read in full."))
				return
			}
			setMessages(func(held []*sessionsv1.Message) []*sessionsv1.Message {
				next := slices.Clone(held)
				for n, each := range next {
					if each.GetId() == message {
						next[n] = whole
					}
				}
				return next
			})
		}()
	}

	rows := make([]m.Node, 0, len(messages)+3)
	if busy && len(messages) == 0 {
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	}
	for n, message := range messages {
		rows = append(rows, historyMessage(historyMessageProps{message: message, anchor: message.GetId() == p.anchor && p.anchor != 0,
			expand: expand}).Key("message:"+strconv.Itoa(n)+":"+strconv.FormatInt(message.GetId(), 10)))
	}
	if !busy && len(messages) == 0 && problem == "" {
		rows = append(rows, kit.Quiet(th, w.T("Nothing is stored for this session yet.")))
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	buttons := []m.Node{}
	if older != "" {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "reader-older", Label: w.T("Earlier messages"), Variant: m.ButtonFlat, Compact: true,
			Loading: busy, OnClick: func() { more(true) }}))
	}
	if newer >= 0 {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "reader-newer", Label: w.T("Later messages"), Variant: m.ButtonFlat, Compact: true,
			Loading: busy, OnClick: func() { more(false) }}))
	}
	buttons = append(buttons, m.Spacer(), m.Button(m.ButtonProps{ID: "reader-close", Label: w.T("Close"), Variant: m.ButtonSolid,
		Compact: true, OnClick: p.close}))
	return m.Dialog(m.DialogProps{Open: true, Title: p.title, Width: kit.DialogWidth(win.W, 120), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, buttons...)},
		m.ScrollView(m.ScrollViewProps{ID: "reader", Focusable: true, AutoFocus: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-10))},
			m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).PadTRBL(0, 1, 0, 0)}, rows...)))
})

// historyMessageProps configure one message in a reader.
type historyMessageProps struct {
	// message is the message, and anchor says whether it is the message where the reader started
	message *sessionsv1.Message
	anchor  bool
	// expand reads a message in full, and is nil where the whole message cannot be read
	expand func(message int64)
}

// historyMessage draws one conversation message: who wrote it and when, what it says, the tools it called, and whether it was
// summed up, taken back or cut short.
var historyMessage = m.Component(func(c *m.Ctx, p historyMessageProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	message := p.message
	words := cmp.Or(message.GetShown(), message.GetText())
	who, ink := w.T("Agent"), th.FGHighlight
	switch message.GetRole() {
	case sessionsv1.Role_ROLE_USER:
		who, ink = w.T("You"), th.Primary
	case sessionsv1.Role_ROLE_TOOL:
		who, ink = cmp.Or(message.GetToolName(), w.T("Tool")), th.FGSecondary
	case sessionsv1.Role_ROLE_SYSTEM:
		who, ink = w.T("System"), th.FGSecondary
	}
	marks := make([]string, 0, 3)
	switch {
	case message.GetSummary():
		who = w.T("Summary of earlier messages")
	case message.GetRemoved():
		marks = append(marks, w.T("taken back"))
	case message.GetCompacted():
		marks = append(marks, w.T("summed up"))
	}
	if message.GetFailed() {
		marks = append(marks, w.T("failed"))
	}
	head := m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)},
		m.Text(who, kit.Line().Bold().FGColor(ink)),
		m.Text(historyStamp(w, message.GetTime()), kit.Line().FGColor(th.FGSecondary)),
		m.Text(strings.Join(marks, ", "), kit.Line().Flex(1).MinW(0).FGColor(kit.Faint(th))),
	)
	var body m.Node
	switch message.GetRole() {
	case sessionsv1.Role_ROLE_ASSISTANT, sessionsv1.Role_ROLE_SYSTEM:
		body = kit.Prose(words)
	case sessionsv1.Role_ROLE_TOOL:
		body = kit.Block(th, words)
	default:
		if strings.TrimSpace(words) != "" {
			body = m.Text(kit.Clean(words), m.NewStyle().WPct(100).FGColor(th.FG).WrapMode(m.WrapWord))
		}
	}
	calls := make([]string, 0, len(message.GetToolCalls()))
	for _, call := range message.GetToolCalls() {
		labels := call.GetLabels()
		if len(labels) == 0 {
			calls = append(calls, strings.TrimSpace(call.GetName()+" "+kit.OneLine(cmp.Or(call.GetShown(), call.GetArguments()))))
			continue
		}
		for _, label := range labels {
			calls = append(calls, strings.TrimSpace(cmp.Or(label.GetText(), label.GetName())+" "+kit.OneLine(label.GetPreview())))
		}
	}
	var cut m.Node
	if message.GetTruncated() && p.expand != nil {
		id := message.GetId()
		cut = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2).Align(m.AlignCenter)},
			m.Text(w.T("Cut to a preview of %s characters", w.Number(message.GetContentChars())), kit.Line().FGColor(th.FGSecondary)),
			m.Button(m.ButtonProps{ID: "expand-" + strconv.FormatInt(id, 10), Label: w.T("Show all"), Variant: m.ButtonFlat, Compact: true,
				OnClick: func() { p.expand(id) }}))
	}
	style := m.NewStyle().WPct(100)
	if p.anchor {
		style = style.BGColor(th.FGHighlightBG).PadXY(1, 0)
	}
	return m.Col(m.Props{Style: style}, head, body, kit.Items(th, core.ToneInfo, calls...), cut)
})
