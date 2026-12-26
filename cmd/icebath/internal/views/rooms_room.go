package views

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	roomsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// An opened room's focus IDs.
const (
	// roomsSay is the message field
	roomsSay = "rooms-say"
	// roomsFeedID is the feed
	roomsFeedID = "rooms-feed"
)

// roomsRoomProps are an opened room's inputs.
type roomsRoomProps struct {
	// id is the room's ID
	id string
	// summary is the list's summary of the room, used until the room's own state arrived
	summary *roomsv1.Room
	// caps are this icebath's room limits, nil until they were read
	caps *roomsv1.CapabilitiesResponse
	// draft is text to put into the message field, and files shows the room's files as the room opens
	draft string
	files bool
	// close goes back to the list of rooms
	close func()
}

// roomsRoom draws an opened room as its conversation: the feed with the newest message at the bottom, what waits for the user, the
// message field, and the members beside it and what each is doing.
var roomsRoom = m.Component(func(c *m.Ctx, p roomsRoomProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	handle := m.UseApp(c)
	win := m.UseWindowSize(c)
	act := roomsUseAct(c)
	feed, earlier := roomsUseFeed(c, p.id)
	text, setText := m.UseUpdater(c, p.draft)
	caret, setCaret := m.UseState(c, m.TextCaret{})
	area := m.UseRef[*m.TextAreaHandle](c, nil)
	thread, setThread := m.UseState(c, "")
	picked, setPicked := m.UseState(c, 0)
	closed, setClosed := m.UseState(c, "")
	chosen, setChosen := m.UseState(c, "")
	browsing, setBrowsing := m.UseState(c, false)
	bottom, setBottom := m.UseState(c, true)
	view := m.UseRef[*m.ViewportHandle](c, nil)
	stopping := m.UseRef(c, time.Time{})
	items := m.UseMemo(c, func() []roomsItem { return roomsItems(w, feed) }, feed.turn, w)
	cast := m.UseMemo(c, func() roomsCast { return roomsCastOf(feed.state, feed.events) }, feed.turn)
	threads := m.UseMemo(c, func() []string { return roomsThreads(feed.events) }, feed.turn)

	room := feed.state.GetRoom()
	if room == nil {
		room = p.summary
	}
	if room == nil {
		room = &roomsv1.Room{Id: p.id}
	}
	status := room.GetStatus()
	live := feed.ready && !feed.over && room.GetDisbanded() == nil

	// The room's files show at once when the view was opened on them.
	m.UseEffect(c, func() m.Cleanup {
		if p.files {
			act.files(room)
		}
		return nil
	}, m.OnMount)

	put := func(next string) { setText(func(string) string { return next }) }
	before := text[:min(caret.ByteOffset, len(text))]
	word, at := roomsMention(before)
	var offers []string
	if word != "" && closed != before && live {
		needle := strings.ToLower(strings.TrimPrefix(word, "@"))
		seen := map[string]bool{}
		offer := func(name string) {
			low := strings.ToLower(name)
			if name != "" && !seen[low] && strings.HasPrefix(low, needle) {
				seen[low] = true
				offers = append(offers, name)
			}
		}
		for _, member := range room.GetMembers() {
			offer(member.GetHandle())
		}
		for _, reserved := range p.caps.GetReservedHandles() {
			offer(reserved)
		}
		if len(offers) == 1 && strings.EqualFold(offers[0], needle) {
			offers = nil
		}
	}
	choice := min(picked, max(0, len(offers)-1))
	accept := func(name string) {
		end := min(caret.ByteOffset, len(text))
		put(text[:at] + "@" + name + " " + text[end:])
		setClosed("")
		setPicked(0)
		if area.Current != nil {
			area.Current.SetCaret(at + len(name) + 2)
		}
	}

	uploads := feed.uploads
	send := func(value string) {
		value = strings.TrimSpace(value)
		files := make([]*roomsv1.File, 0, len(uploads))
		for _, upload := range uploads {
			if file := upload.GetFile(); file != nil {
				files = append(files, file)
			}
		}
		if !live || value == "" && len(files) == 0 {
			return
		}
		if most := int(p.caps.GetTextBytes()); most > 0 && len(value) > most {
			act.app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Rooms"), Key: "rooms-long",
				Text: w.T("A room message takes up to %s of text. Send the rest as a file.", w.Size(float64(most)))})
			return
		}
		put("")
		setClosed("")
		if view.Current != nil {
			view.Current.ScrollToEnd()
		}
		id, to := p.id, thread
		act.run.Do(w.T("Send"), func(ctx context.Context, conn core.Conn) error {
			_, err := roomsService(conn).Send(ctx, &roomsv1.SendRequest{Room: id, Text: value, Files: files, Id: uuid.NewString(), Thread: to})
			if err != nil {
				setText(func(now string) string {
					if strings.TrimSpace(now) == "" {
						return value
					}
					return now
				})
			}
			return err
		})
	}

	where := -1
	for n := range items {
		if items[n].key == chosen {
			where = n
		}
	}
	choose := func(to int) {
		if len(items) == 0 {
			return
		}
		to = max(0, min(to, len(items)-1))
		setChosen(items[to].key)
		if view.Current != nil {
			view.Current.ScrollToIndex(to, m.ScrollAlignAuto)
		}
	}
	browse := func() {
		handle.SetFocus(roomsFeedID)
		if where < 0 && len(items) > 0 {
			setChosen(items[len(items)-1].key)
		}
	}
	reply := func(in string) {
		setThread(in)
		handle.SetFocus(roomsSay)
	}

	say := func(ev *m.KeyEvent) {
		took := true
		switch {
		case len(offers) > 0 && (ev.Key == m.KeyDown || ev.Matches("ctrl+n")):
			setPicked((choice + 1) % len(offers))
		case len(offers) > 0 && (ev.Key == m.KeyUp || ev.Matches("ctrl+p")):
			setPicked((choice - 1 + len(offers)) % len(offers))
		case len(offers) > 0 && (ev.Key == m.KeyTab || ev.Key == m.KeyEnter && ev.Mod == 0):
			accept(offers[choice])
		case len(offers) > 0 && ev.Key == m.KeyEscape:
			setClosed(before)
		case ev.Key == m.KeyEscape && thread != "" && strings.TrimSpace(text) == "":
			setThread("")
		case ev.Key == m.KeyEscape && strings.TrimSpace(text) != "":
			if time.Since(stopping.Current) < 600*time.Millisecond {
				put("")
			}
			stopping.Current = time.Now()
		case ev.Key == m.KeyPageUp || ev.Key == m.KeyPageDown:
			took = false
			browse()
		default:
			took = false
		}
		if took {
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}
	reading := func(ev *m.KeyEvent) {
		if ev.Mod&(m.ModCtrl|m.ModAlt|m.ModSuper) != 0 {
			return
		}
		took := true
		switch {
		case ev.Key == m.KeyEscape && live:
			handle.SetFocus(roomsSay)
		case ev.Key == m.KeyUp || ev.Matches("k"):
			if where < 0 {
				choose(len(items) - 1)
			} else {
				choose(where - 1)
			}
		case ev.Key == m.KeyDown || ev.Matches("j"):
			if where >= 0 {
				choose(where + 1)
			}
		case ev.Matches("g"):
			choose(0)
		case ev.Matches("G"):
			choose(len(items) - 1)
			if view.Current != nil {
				view.Current.ScrollToEnd()
			}
		default:
			took = false
		}
		if took {
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}

	// The keys that act on the chosen row work while the feed has the keys, and the room's own keys work everywhere but in the
	// message field, which takes every letter.
	typing := live && !browsing
	var acts []kit.Action
	if browsing && where >= 0 {
		it := items[where]
		switch it.kind {
		case roomsMore:
			acts = append(acts, kit.Action{Key: "enter", Title: w.T("read earlier"), Main: true, Run: earlier})
		case roomsSaid, roomsNoted:
			if live {
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("reply"), Main: true, Run: func() { reply(it.thread) }})
			}
			acts = append(acts, kit.Action{Key: "o", Title: w.T("open"), Run: func() { act.event(p.id, it) }})
			if strings.TrimSpace(it.text) != "" {
				acts = append(acts, kit.Action{Key: "c", Title: w.T("copy"), Run: func() { act.copy(it.text) }})
			}
		}
	}
	if typing {
		acts = append(acts,
			kit.Action{Key: "enter", Title: w.T("send"), Run: func() { send(text) }},
			kit.Action{Key: "pgup", Title: w.T("read the room"), Run: browse},
		)
	}
	for _, action := range act.actions(room, feed.state) {
		action.Quiet = action.Quiet || typing
		acts = append(acts, action)
	}
	acts = append(acts,
		kit.Action{Key: "a", Title: w.T("attach"), Quiet: typing, Off: off(!live, w.T("The room takes no more messages.")),
			Run: func() { act.attach(p.id) }},
		kit.Action{Key: "s", Title: w.T("settings"), Quiet: typing, Run: func() { act.nav.Setting("rooms") }},
		kit.Action{Key: ":", Title: w.T("command"), Quiet: true, Run: act.command},
	)

	words, _, _ := roomsState(w, room)
	note := w.N(len(room.GetMembers()), "%d member", "%d members", len(room.GetMembers()))
	if words != "" {
		note += "  ·  " + words
	}
	if room.GetReplica() {
		note += "  ·  " + w.T("copy from %s", cmp.Or(room.GetHome(), room.GetAuthority()))
	}

	var body m.Node
	switch {
	case feed.over:
		body = kit.Empty(kit.EmptyProps{Problem: cmp.Or(feed.gone, w.T("The room can no longer be read here."))})
	case !feed.ready && feed.problem != "":
		body = kit.Empty(kit.EmptyProps{Problem: feed.problem})
	case !feed.ready:
		body = kit.Empty(kit.EmptyProps{Loading: true})
	default:
		var jump m.Node
		if !bottom {
			jump = m.Row(m.Props{Style: m.NewStyle().Absolute().BottomOffset(0).WPct(100).H(1).Justify(m.JustifyCenter).IgnorePointer()},
				m.Button(m.ButtonProps{ID: "rooms-newest", Label: w.As("messages", "Newest") + " ↓", Variant: m.ButtonFilled, Compact: true,
					Rounded: m.RadiusPill, OnClick: func() {
						if view.Current != nil {
							view.Current.ScrollToEnd()
						}
					}}))
		}
		link := act.nav.Link
		list := m.Col(m.Props{
			Style:            m.NewStyle().WPct(100).Flex(1).MinH(0),
			OnKeyDownCapture: reading,
			OnFocus:          func(*m.FocusEvent) { setBrowsing(true) },
			OnBlur:           func(*m.FocusEvent) { setBrowsing(false) },
		},
			m.VirtualViewport(m.VirtualViewportProps[roomsItem]{
				ID:        roomsFeedID,
				AutoFocus: !live,
				Items:     items,
				ItemKey:   func(it roomsItem) string { return it.key },
				FollowEnd: true,
				Overscan:  4,
				EstimateHeight: func(it roomsItem, width int) int {
					return roomsEstimate(it, min(width, roomsMeasure))
				},
				RenderItem: func(it roomsItem, _ int) m.Node {
					key := it.key
					return roomsEntry(roomsEntryProps{item: it, chosen: browsing && key == chosen, link: link, pick: func() {
						setChosen(key)
						handle.SetFocus(roomsFeedID)
					}})
				},
				OnRangeChange: func(start, _ int) {
					if start == 0 {
						earlier()
					}
				},
				HandleRef:  view,
				OnAtBottom: setBottom,
				Style:      kit.Fill(),
			}),
			jump,
		)
		dock := roomsDock(th, w, act, p.id, room, feed, cast, p.caps)
		var field m.Node
		if live {
			field = roomsField(th, w, roomsFieldParts{
				text: text, thread: thread, offers: offers, choice: choice, uploads: uploads, area: area,
				change: func(next string) {
					put(next)
					setPicked(0)
				},
				caret: setCaret, send: send, keys: say, accept: accept, unthread: func() { setThread("") },
				withdraw: func(upload string) { act.withdraw(p.id, upload) },
			})
		}
		left := m.Col(m.Props{Style: m.NewStyle().HPct(100).Flex(1).MinW(0)}, list, dock, field)
		body = left
		if win.W >= 112 {
			body = m.Row(m.Props{Style: kit.Fill().GapAll(2)},
				left,
				m.Surface(m.SurfaceProps{Elevation: -1, Borderless: true, Rounded: m.RadiusMD,
					Style: m.NewStyle().HPct(100).W(36).Fixed().PadXY(2, 1)},
					roomsSide(th, w, feed.state, status, threads, thread, reply)),
			)
		}
	}
	return kit.Page(kit.PageProps{Title: kit.OneLine(cmp.Or(room.GetName(), p.id)), Note: note, Close: p.close,
		Busy: act.run.Busy || status.GetWorking(), Actions: acts}, body)
})

// roomsMention returns the handle the user types at the end of typed, from its "@" on, and where it starts.
func roomsMention(typed string) (string, int) {
	at := strings.LastIndexByte(typed, '@')
	if at < 0 {
		return "", 0
	}
	if at > 0 && !strings.ContainsRune(" \t\n(", rune(typed[at-1])) {
		return "", 0
	}
	word := typed[at:]
	if strings.ContainsAny(word, " \t\n") {
		return "", 0
	}
	return word, at
}

// roomsThreads returns the threads a room's kept messages went to, the thread used last first.
func roomsThreads(events []*roomsv1.Event) []string {
	var threads []string
	seen := map[string]bool{}
	for n := len(events) - 1; n >= 0; n-- {
		thread := roomsThread(events[n].GetMessage().GetThread())
		if thread != "" && !seen[thread] {
			seen[thread] = true
			threads = append(threads, thread)
		}
	}
	return threads
}

// roomsFieldParts are an opened room's message field inputs.
type roomsFieldParts struct {
	// text is the field's text, and thread the thread the next message goes to, or empty to reach the main thread
	text, thread string
	// offers are the handles that complete what the user types after "@", and choice the offer Tab takes
	offers []string
	choice int
	// uploads are the files that go with the next message
	uploads []*roomsv1.Upload
	// area is where the field keeps its handle
	area *m.Ref[*m.TextAreaHandle]
	// change hears what the user typed, caret where the cursor went, send the message to send and keys every key first
	change func(string)
	caret  func(m.TextCaret)
	send   func(string)
	keys   func(*m.KeyEvent)
	// accept takes a handle the user picked, unthread sends the next message to the main thread again, and withdraw deletes an upload
	accept   func(string)
	unthread func()
	withdraw func(upload string)
}

// roomsField draws an opened room's message field with the files that go with the next message, the thread it goes to, and the
// handles that complete what the user types.
func roomsField(th m.Theme, w *lang.Language, p roomsFieldParts) m.Node {
	rows := make([]m.Node, 0, 4)
	if len(p.uploads) > 0 {
		chips := []m.Node{m.Text(w.T("With your next message"), kit.Line().FGColor(th.FGSecondary))}
		var until time.Time
		for _, upload := range p.uploads {
			key, file := upload.GetUpload(), upload.GetFile()
			if expires := roomsTime(upload.GetExpires()); !expires.IsZero() && (until.IsZero() || expires.Before(until)) {
				until = expires
			}
			chips = append(chips, m.Button(m.ButtonProps{ID: "rooms-upload-" + key, Variant: m.ButtonFlat, Compact: true, Rounded: m.RadiusPill,
				Label: kit.OneLine(file.GetName()) + "  " + w.Size(float64(file.GetSize())) + "  ×", OnClick: func() { p.withdraw(key) }}))
		}
		if !until.IsZero() {
			chips = append(chips, m.Text(w.T("kept until %s", w.Clock(until)), kit.Line().FGColor(kit.Faint(th))))
		}
		rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).WrapItems().Align(m.AlignCenter).PadXY(1, 0)}, chips...))
	}
	if p.thread != "" {
		rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter).PadXY(1, 0)},
			m.Text(w.T("Replying in %s", p.thread), kit.Line().FGColor(th.FGSecondary)),
			m.Button(m.ButtonProps{ID: "rooms-unthread", Label: w.T("main thread"), Variant: m.ButtonText, OnClick: p.unthread}),
		))
	}
	if len(p.offers) > 0 {
		chips := make([]m.Node, 0, len(p.offers)+1)
		for n, offered := range p.offers {
			style := kit.Line().PadXY(1, 0).FGColor(th.FGSecondary).CursorShape(m.MouseShapePointer)
			if n == p.choice {
				style = style.FGColor(th.Primary).Bold().BGColor(th.FGHighlightBG)
			}
			chips = append(chips, m.Box(m.Props{Key: "offer:" + offered, Style: m.NewStyle().H(1).Fixed(),
				OnClick: func(*m.MouseEvent) { p.accept(offered) }}, m.Text("@"+offered, style)))
		}
		chips = append(chips, m.Text(w.T("tab picks"), kit.Line().FGColor(kit.Faint(th))))
		rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1).PadXY(1, 0).Clip()}, chips...))
	}
	hint := w.T("Say something to the room, @ to address a member")
	if p.thread != "" {
		hint = w.T("Reply in %s", p.thread)
	}
	text := p.text
	rows = append(rows, m.TextArea(m.TextAreaProps{
		ID: roomsSay, AutoFocus: true, Value: &text, Placeholder: hint, MinRows: 1, MaxRows: 10, SoftWrap: true, SubmitOnEnter: true,
		HandleRef: p.area, OnChange: p.change, OnSubmit: p.send, OnKeyDown: p.keys, OnCaretChange: p.caret,
		Style: m.NewStyle().WPct(100).PadXY(2, 0).Rounded(m.RadiusLG),
	}))
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).Fixed().GapAll(0).MarginTRBL(1, 0, 0, 0)}, rows...)
}

// roomsDock draws over an opened room's message field what the room wants from the user: why it does not take messages, what runs
// and how to stop it, a discussion that paused, approval prompts, and replies that wait.
func roomsDock(th m.Theme, w *lang.Language, act roomsAct, id string, room *roomsv1.Room, feed roomsFeed, cast roomsCast,
	caps *roomsv1.CapabilitiesResponse) m.Node {
	status := room.GetStatus()
	rows := make([]m.Node, 0, 8)
	quiet := func(key, text string, tone core.Tone) {
		ink := th.FGSecondary
		if tone != core.ToneInfo {
			ink = kit.Tone(th, tone)
		}
		rows = append(rows, m.Text(kit.Clean(text), m.NewStyle().FGColor(ink).WrapMode(m.WrapWord).PadXY(1, 0)).Key(key))
	}
	switch {
	case room.GetDisbanded() != nil:
		quiet("disbanded", w.T("The room was disbanded %s. Its log stays readable for a while.", roomsSince(w, room.GetDisbanded())), core.ToneInfo)
	case room.GetReplica():
		said := w.T("%s hosts this room and shares a copy with you. What you do here reaches it at the next sync.",
			cmp.Or(room.GetHome(), room.GetAuthority()))
		if n := int(room.GetQueued()); n > 0 {
			said += " " + w.N(n, "%d change waits for it.", "%d changes wait for it.", n)
		}
		quiet("replica", said, core.ToneInfo)
	case !room.GetHere():
		quiet("elsewhere", w.T("Another icebath hosts this room, and replies run there."), core.ToneInfo)
	case caps != nil && !caps.GetDriver():
		rows = append(rows, m.Row(m.Props{Key: "driver", Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter).PadXY(1, 0)},
			m.Text(w.T("The rooms service is not running, so member replies wait."), m.NewStyle().Flex(1).MinW(0).FGColor(th.Warning).WrapMode(m.WrapWord)),
			m.Button(m.ButtonProps{ID: "rooms-services", Label: w.T("Services"), Variant: m.ButtonFlat, Compact: true,
				OnClick: func() { act.nav.Open("services", "rooms") }}),
		))
	}
	if feed.ready && feed.problem != "" {
		quiet("problem", feed.problem, core.ToneError)
	}
	stalled := false
	for _, pending := range status.GetPending() {
		stalled = stalled || pending.GetStatus() == "stalled"
	}
	if said := status.GetError(); said != "" && !stalled {
		quiet("error", said, core.ToneError)
	}
	if working := roomsWorking(w, status, cast); working != "" && room.GetDisbanded() == nil {
		rows = append(rows, m.Row(m.Props{Key: "working", Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter).PadXY(1, 0)},
			m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}),
			m.Text(working, kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			m.Button(m.ButtonProps{ID: "rooms-stop", Label: w.T("Stop") + "  space", Variant: m.ButtonFlat, Role: m.RoleDanger, Compact: true,
				OnClick: func() { act.stop(room) }}),
		))
	}
	if pause := status.GetPause(); pause.GetPaused() {
		spent := pause.GetMost() > 0 && pause.GetGrants() >= pause.GetMost()
		said := w.T("The discussion paused at its limit.")
		if most := int(pause.GetMost()); most > 0 {
			left := max(0, most-int(pause.GetGrants()))
			said += " " + w.N(left, "%d continuation is left.", "%d continuations are left.", left)
		}
		discussion := pause.GetDiscussion()
		rows = append(rows, m.Row(m.Props{Key: "pause", Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter).PadXY(1, 0)},
			kit.Dot(th, core.ToneWarn),
			m.Text(said, m.NewStyle().Flex(1).MinW(0).FGColor(th.FG).WrapMode(m.WrapWord)),
			m.Button(m.ButtonProps{ID: "rooms-continue", Label: w.T("Continue") + "  space", Variant: m.ButtonSolid, Compact: true, Disabled: spent,
				OnClick: func() { act.resume(room, discussion) }}),
		))
	}
	for _, ask := range status.GetApprovals() {
		rows = append(rows, roomsApproval(th, w, ask, cast.name(ask.GetMember()), func(choice string) { act.approve(id, ask, choice) }))
	}
	for _, pending := range status.GetPending() {
		who := cast.name(pending.GetMember())
		rows = append(rows, roomsPendingRow(th, w, pending, who, func() { act.retry(id, pending) }, func() { act.discard(id, pending, who) }))
	}
	if len(rows) == 0 {
		return nil
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).Fixed().GapAll(1).MarginTRBL(1, 0, 0, 0)}, rows...)
}

// roomsWorking returns who works in a room right now, in one line, and nothing while no reply runs or waits.
func roomsWorking(w *lang.Language, status *roomsv1.Status, cast roomsCast) string {
	var parts []string
	for _, task := range status.GetTasks() {
		who := cast.name(task.GetMember())
		switch task.GetStatus() {
		case "running":
			if tool := task.GetTool(); tool != "" {
				parts = append(parts, w.T("%s replies, using %s", who, tool))
			} else {
				parts = append(parts, w.T("%s replies", who))
			}
		case "queued":
			parts = append(parts, w.T("%s is queued", who))
		case "stopping":
			parts = append(parts, w.T("%s stops", who))
		}
	}
	return strings.Join(parts, "  ·  ")
}

// roomsChoice returns how an answer to an approval prompt reads on its button.
func roomsChoice(w *lang.Language, choice string) string {
	switch choice {
	case "once":
		return w.T("Allow once")
	case "session":
		return w.T("Allow for this session")
	case "always":
		return w.T("Always allow")
	case "deny":
		return w.T("Deny")
	}
	return choice
}

// roomsApproval draws an approval prompt a member waits on: what it wants to run and why, and one button for each answer it takes.
func roomsApproval(th m.Theme, w *lang.Language, ask *roomsv1.Approval, who string, answer func(choice string)) m.Node {
	title := kit.OneLine(ask.GetTitle())
	if title == "" {
		title = w.T("%s asks for your approval", who)
	} else {
		title = w.T("%s asks: %s", who, title)
	}
	head := []m.Node{m.Text(title, m.NewStyle().Flex(1).MinW(0).Bold().FGColor(th.FGHighlight).WrapMode(m.WrapWord))}
	if deadline := roomsTime(ask.GetDeadline()); !deadline.IsZero() {
		head = append(head, m.Text(w.T("until %s", w.Clock(deadline)), kit.Line().FGColor(th.Warning)))
	}
	rows := []m.Node{m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)}, head...)}
	if command := strings.TrimSpace(ask.GetCommand()); command != "" {
		rows = append(rows, kit.Block(th, command))
	}
	if why := strings.TrimSpace(ask.GetReason()); why != "" {
		rows = append(rows, kit.Quiet(th, why))
	}
	if picked := ask.GetChoice(); picked != "" {
		rows = append(rows, m.Text(w.T("Answered: %s. The reply continues once it reads the answer.", roomsChoice(w, picked)),
			m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	} else {
		buttons := make([]m.Node, 0, len(ask.GetChoices()))
		for n, choice := range ask.GetChoices() {
			variant, role := m.ButtonFlat, m.RoleDefault
			switch {
			case choice == "deny":
				role = m.RoleDanger
			case n == 0:
				variant, role = m.ButtonSolid, m.RolePrimary
			}
			buttons = append(buttons, m.Button(m.ButtonProps{ID: "rooms-approve-" + ask.GetTask() + "-" + ask.GetRequest() + "-" + choice,
				Label: roomsChoice(w, choice), Variant: variant, Role: role, Compact: true, OnClick: func() { answer(choice) }}))
		}
		rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).WrapItems()}, buttons...))
	}
	return m.Surface(m.SurfaceProps{Elevation: 1, Borderless: true, Rounded: m.RadiusMD,
		Style: m.NewStyle().WPct(100).PadXY(2, 0).Col().GapAll(0)}, rows...).Key("ask:" + ask.GetTask() + ":" + ask.GetRequest())
}

// roomsPendingRow draws a reply or a preparation that waits for the user, with the ways to run it again or drop it.
func roomsPendingRow(th m.Theme, w *lang.Language, pending *roomsv1.Pending, who string, retry, discard func()) m.Node {
	tone := core.ToneWarn
	if pending.GetStatus() == "stalled" {
		tone = core.ToneError
	}
	cells := []m.Node{
		kit.Dot(th, tone),
		m.Text(roomsPendingWords(w, pending, who), m.NewStyle().Flex(1).MinW(0).FGColor(th.FG).WrapMode(m.WrapWord)),
	}
	if since := roomsSince(w, pending.GetSince()); since != "" {
		cells = append(cells, m.Text(since, kit.Line().FGColor(kit.Faint(th))))
	}
	key := pending.GetTask()
	if pending.GetRetry() {
		cells = append(cells, m.Button(m.ButtonProps{ID: "rooms-retry-" + key, Label: w.As("verb", "Retry"), Variant: m.ButtonSolid, Compact: true,
			OnClick: retry}))
	}
	if pending.GetDiscard() {
		cells = append(cells, m.Button(m.ButtonProps{ID: "rooms-discard-" + key, Label: w.T("Discard"), Variant: m.ButtonFlat, Role: m.RoleDanger,
			Compact: true, OnClick: discard}))
	}
	return m.Row(m.Props{Key: "pending:" + key, Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter).PadXY(1, 0)}, cells...)
}

// roomsSide draws what sits beside an opened room's feed: its members and what each is doing, its purpose and notes, who answers,
// the threads its messages went to, and the peers sharing it.
func roomsSide(th m.Theme, w *lang.Language, state *roomsv1.StateResponse, status *roomsv1.Status, threads []string, thread string,
	reply func(thread string)) m.Node {
	room, set := state.GetRoom(), state.GetSettings()
	members := make([]m.Node, 0, len(room.GetMembers()))
	for _, member := range room.GetMembers() {
		tone, doing := roomsDoing(w, member, status)
		if room.GetDisbanded() != nil {
			tone, doing = core.ToneInfo, ""
		}
		top := []m.Node{kit.Dot(th, tone), m.Text(roomsMemberName(member), kit.Line().FGColor(th.FG).Flex(1).MinW(0))}
		if set.GetRouting() == "lead" && set.GetLead() == member.GetId() {
			top = append(top, m.Text(w.T("lead"), kit.Line().FGColor(th.Primary)))
		}
		under := roomsMemberWhere(w, member)
		ink := th.FGSecondary
		if doing != "" {
			under, ink = doing, kit.Tone(th, tone)
			if tone == core.ToneInfo {
				ink = th.FGSecondary
			}
		}
		members = append(members, m.Col(m.Props{Key: member.GetId(), Style: m.NewStyle().WPct(100)},
			m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, top...),
			m.Text(under, kit.Line().FGColor(ink).PadTRBL(0, 0, 0, 2)),
		))
	}
	var lanes []m.Node
	if len(threads) > 0 {
		all := append([]string{""}, threads...)
		lanes = make([]m.Node, 0, len(all))
		for _, lane := range all {
			title := lane
			if lane == "" {
				title = w.T("main thread")
			}
			style := kit.Line().FGColor(th.FGSecondary).CursorShape(m.MouseShapePointer)
			if lane == thread {
				style = style.FGColor(th.Primary).Bold()
			}
			lanes = append(lanes, m.Box(m.Props{Key: "thread:" + lane, Style: m.NewStyle().WPct(100).H(1).Fixed(),
				OnClick: func(*m.MouseEvent) { reply(lane) }}, m.Text(title, style)))
		}
	}
	shares := make([]string, 0, len(room.GetShares()))
	for _, share := range room.GetShares() {
		shares = append(shares, roomsShareWords(w, share))
	}
	return m.ScrollView(m.ScrollViewProps{ID: "rooms-side", Focusable: true, Style: kit.Fill()},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Part(th, w.T("Members"), members...),
			kit.Part(th, w.T("Purpose"), kit.Quiet(th, set.GetPurpose())),
			kit.Part(th, w.T("Shared notes"), kit.Quiet(th, set.GetNotes())),
			kit.Part(th, w.T("Who answers"), kit.Quiet(th, roomsRouting(w, set.GetRouting()))),
			kit.Part(th, w.T("Threads"), lanes...),
			kit.Part(th, w.T("Shared with"), kit.Items(th, core.ToneInfo, shares...)),
		))
}
