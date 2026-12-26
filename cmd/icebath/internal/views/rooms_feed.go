package views

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	roomsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// roomsTail is how many events an opened room reads at first, counted back from its last event, and how many each read of earlier
// events adds.
const roomsTail = 100

// roomsMeasure bounds the width of a feed row, so its lines stay easy to read.
const roomsMeasure = 110

// roomsMain is the server's name for the thread a message goes to without a thread.
const roomsMain = "main"

// roomsFeed is what the view keeps about a room it follows.
type roomsFeed struct {
	// state is the room's whole state, nil until the first snapshot arrived
	state *roomsv1.StateResponse
	// uploads are the files that wait for the next message
	uploads []*roomsv1.Upload
	// events are the room's log events the view keeps, in sequence order with no gap
	events []*roomsv1.Event
	// ready says the first snapshot arrived
	ready bool
	// over says the room can no longer be read here, and gone why, in the server's words
	over bool
	gone string
	// problem says why the room could not be followed
	problem string
	// reading says earlier events are being read
	reading bool
	// turn changes with every change, so what is drawn from the feed knows when to draw again
	turn uint64
}

// apply returns the feed with change applied: a snapshot replacing everything it held, or the events that follow the last one held.
func (f roomsFeed) apply(change icebath.RoomChange) roomsFeed {
	f.turn++
	if change.Gone {
		f.over, f.gone = true, change.GoneWords
		return f
	}
	if change.Over {
		f.events = slices.Clone(change.Events)
		f.ready, f.problem = true, ""
	} else if len(change.Events) > 0 {
		events := make([]*roomsv1.Event, 0, len(f.events)+len(change.Events))
		events = append(events, f.events...)
		for _, event := range change.Events {
			if n := len(events); n == 0 || event.GetSeq() > events[n-1].GetSeq() {
				events = append(events, event)
			}
		}
		f.events = events
	}
	if change.State != nil {
		f.state = change.State
	}
	if change.Uploads != nil {
		f.uploads = change.Uploads.GetUploads()
	}
	return f
}

// roomsUseFeed follows the room id and returns what the view keeps about it, with the way to read the events before the first event kept.
func roomsUseFeed(c *m.Ctx, id string) (roomsFeed, func()) {
	app := kit.UseApp(c)
	link := kit.UseLink(c)
	feed, setFeed := m.UseUpdater(c, roomsFeed{})
	live := m.UseRef[*icebath.RoomFollower](c, nil)
	liveCtx := m.UseRef(c, context.Context(nil))
	reading := m.UseRef(c, new(atomic.Bool))
	m.UseEffect(c, func() m.Cleanup {
		if link.Phase != core.Connected || id == "" {
			return nil
		}
		client := app.Client()
		if client == nil {
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		follower := client.FollowRoom(ctx, &roomsv1.FollowRequest{Room: id, Tail: roomsTail, Disbanded: true}, func(change icebath.RoomChange) {
			if ctx.Err() == nil {
				setFeed(func(f roomsFeed) roomsFeed { return f.apply(change) })
			}
		}, icebath.FollowOptions{})
		live.Current = follower
		liveCtx.Current = ctx
		go func() {
			<-follower.Done()
			if err := follower.Err(); err != nil && ctx.Err() == nil {
				said := app.Say(err)
				setFeed(func(f roomsFeed) roomsFeed {
					f.problem = said
					f.turn++
					return f
				})
			}
		}()
		return func() {
			cancel()
			if live.Current == follower {
				live.Current = nil
				liveCtx.Current = nil
			}
			go follower.Stop()
		}
	}, link.Epoch, link.Phase, id)

	first := int64(0)
	if len(feed.events) > 0 {
		first = feed.events[0].GetSeq()
	}
	earlier := func() {
		follower, ctx := live.Current, liveCtx.Current
		if follower == nil || ctx == nil || first <= 1 || !reading.Current.CompareAndSwap(false, true) {
			return
		}
		setFeed(func(f roomsFeed) roomsFeed {
			f.reading = true
			f.turn++
			return f
		})
		go func() {
			_, err := follower.Earlier(ctx, roomsTail)
			reading.Current.Store(false)
			if ctx.Err() != nil {
				return
			}
			setFeed(func(f roomsFeed) roomsFeed {
				f.reading = false
				f.turn++
				if err == nil && live.Current == follower {
					f.events = follower.Events()
				}
				return f
			})
			if err != nil {
				app.Fail(app.Words.Get().T("Earlier messages"), err)
			}
		}()
	}
	return feed, earlier
}

// roomsCast finds the members of a room by ID: those seated now, and those a change of members in the held events names.
type roomsCast map[string]*roomsv1.Member

// roomsCastOf returns the members state seats and the members the changes among events name, by ID.
func roomsCastOf(state *roomsv1.StateResponse, events []*roomsv1.Event) roomsCast {
	cast := roomsCast{}
	for _, event := range events {
		change := event.GetMembership()
		for _, member := range change.GetPrevious() {
			cast[member.GetId()] = member
		}
		for _, member := range change.GetMembers() {
			cast[member.GetId()] = member
		}
	}
	for _, member := range state.GetRoom().GetMembers() {
		cast[member.GetId()] = member
	}
	return cast
}

// name returns what the member id is called, and the ID itself when no member known has it.
func (s roomsCast) name(id string) string {
	if member := s[id]; member != nil {
		return roomsMemberName(member)
	}
	return id
}

// names returns what the members ids are called, as one list.
func (s roomsCast) names(w *lang.Language, ids []string) string {
	named := make([]string, 0, len(ids))
	for _, id := range ids {
		named = append(named, s.name(id))
	}
	return w.List(named...)
}

// roomsKind says what one feed row shows.
type roomsKind uint8

const (
	// roomsSaid is a message the user or a member wrote
	roomsSaid roomsKind = iota
	// roomsNoted is something that happened in the room, told in one line
	roomsNoted
	// roomsMore offers the events before the first one held
	roomsMore
	// roomsReading says the events before the first one held are being read
	roomsReading
	// roomsStart marks the start of the room's log
	roomsStart
)

// roomsItem is one row in a room's feed.
type roomsItem struct {
	// key tells the row from every other row in the feed
	key string
	// kind says what the row shows
	kind roomsKind
	// event is the log event the row shows, and nil at the top row
	event *roomsv1.Event
	// who is the author's name and handle the member's handle
	who, handle string
	// by tells one author from another, and mine says the user here wrote the message
	by   string
	mine bool
	// head says the row starts with its author and time, which a message right after another from the same author leaves out
	head bool
	// gap is how many empty rows lie over the row
	gap int
	// text is what the row says: the message, or the line about what happened
	text string
	// markdown draws the text as Markdown, the format members write
	markdown bool
	// tone colors the line about what happened
	tone core.Tone
	// files are the files the message carries, and to lists the members they are meant for
	files []*roomsv1.File
	to    string
	// tools says which tool calls the member made for the reply
	tools string
	// thread is the discussion thread, and empty in the main thread
	thread string
	// at is when it happened
	at time.Time
}

// same reports whether two rows draw the same.
func (a roomsItem) same(b roomsItem) bool {
	return a.key == b.key && a.kind == b.kind && a.event == b.event && a.who == b.who && a.handle == b.handle && a.head == b.head &&
		a.gap == b.gap && a.text == b.text && a.tone == b.tone && a.to == b.to && a.tools == b.tools && a.thread == b.thread
}

// roomsThread returns the thread a message belongs to, and nothing in the main thread.
func roomsThread(thread string) string {
	if thread == roomsMain {
		return ""
	}
	return thread
}

// roomsKey returns what tells an event's row from every other row.
func roomsKey(event *roomsv1.Event) string {
	if id := event.GetId(); id != "" {
		return "e:" + id
	}
	return "s:" + strconv.FormatInt(event.GetSeq(), 10)
}

// roomsActor returns what the author of an event is called, "You" for the user here.
func roomsActor(w *lang.Language, actor *roomsv1.Actor) string {
	if actor.GetKind() == "user" && actor.GetId() == "local" {
		return w.T("You")
	}
	return kit.OneLine(cmp.Or(actor.GetName(), actor.GetProfile(), actor.GetId(), w.T("Someone")))
}

// roomsItems lays a room's kept events out as feed rows, oldest first, under a row that offers what came before.
func roomsItems(w *lang.Language, feed roomsFeed) []roomsItem {
	cast := roomsCastOf(feed.state, feed.events)
	replies := map[string]bool{}
	tools := map[string]*roomsv1.Tools{}
	for _, event := range feed.events {
		if event.GetReply() != nil {
			replies[event.GetId()] = true
		}
		if used := event.GetTools(); used.GetReply() != "" {
			tools[used.GetReply()] = used
		}
	}
	items := make([]roomsItem, 0, len(feed.events)+1)
	if len(feed.events) > 0 {
		top := roomsItem{key: "top", kind: roomsStart, text: w.T("The room starts here")}
		if feed.events[0].GetSeq() > 1 {
			top.kind, top.text = roomsMore, w.T("Earlier messages")
			if feed.reading {
				top.kind, top.text = roomsReading, w.T("Reading earlier messages")
			}
		}
		items = append(items, top)
	}
	for _, event := range feed.events {
		if used := event.GetTools(); used != nil && replies[used.GetReply()] {
			continue
		}
		item, shown := roomsItemOf(w, cast, event, tools[event.GetId()])
		if !shown {
			continue
		}
		if n := len(items); n > 0 {
			before := items[n-1]
			switch {
			case item.kind == roomsSaid && before.kind == roomsSaid && before.by == item.by && before.thread == item.thread &&
				item.at.Sub(before.at) < 5*time.Minute:
				item.head, item.gap = false, 0
			case item.kind == roomsSaid:
				item.head, item.gap = true, 1
			case before.kind == roomsSaid:
				item.gap = 1
			}
		} else if item.kind == roomsSaid {
			item.head = true
		}
		items = append(items, item)
	}
	return items
}

// roomsItemOf returns the feed row an event makes, and false when the feed leaves the event out: a reply's start and end, which the
// members beside the feed show while they happen, and a discussion that settled.
func roomsItemOf(w *lang.Language, cast roomsCast, event *roomsv1.Event, used *roomsv1.Tools) (roomsItem, bool) {
	item := roomsItem{key: roomsKey(event), kind: roomsNoted, event: event, at: roomsTime(event.GetAt())}
	actor := event.GetActor()
	reason := func(words, code string) string { return kit.OneLine(cmp.Or(words, code)) }
	switch {
	case event.GetMessage() != nil:
		said := event.GetMessage()
		item.kind, item.text, item.files = roomsSaid, said.GetText(), said.GetFiles()
		item.mine = actor.GetKind() == "user" && actor.GetId() == "local"
		item.who, item.by = roomsActor(w, actor), "user:"+actor.GetId()+":"+actor.GetName()
		if item.mine {
			item.who = w.T("You")
		}
		item.thread = roomsThread(said.GetThread())
	case event.GetReply() != nil:
		reply := event.GetReply()
		member := reply.GetCoordinates().GetMember()
		item.kind, item.text, item.files, item.markdown = roomsSaid, reply.GetText(), reply.GetFiles(), true
		item.who, item.by = cast.name(member), "member:"+member
		if seat := cast[member]; seat != nil {
			item.handle = seat.GetHandle()
		} else if name := kit.OneLine(actor.GetName()); name != "" {
			item.who = name
		}
		// A handle equal to the name adds nothing, so the row leaves it out.
		if strings.EqualFold(item.handle, item.who) {
			item.handle = ""
		}
		item.thread = roomsThread(reply.GetCoordinates().GetThread())
		if len(reply.GetTo()) > 0 {
			item.to = cast.names(w, reply.GetTo())
		}
		item.tools = roomsToolsLine(w, used)
	case event.GetStart() != nil:
		start := event.GetStart()
		if start.GetGeneration() <= 1 {
			return item, false
		}
		item.text = w.T("%s tries the reply again, attempt %d.", cast.name(start.GetCoordinates().GetMember()), start.GetGeneration())
		item.thread = roomsThread(start.GetCoordinates().GetThread())
	case event.GetSettlement() != nil:
		settled := event.GetSettlement()
		if !settled.GetPassed() {
			return item, false
		}
		item.text = w.T("%s passed.", cast.name(settled.GetCoordinates().GetMember()))
		item.thread = roomsThread(settled.GetCoordinates().GetThread())
	case event.GetFailure() != nil:
		failed := event.GetFailure()
		item.text = w.T("%s could not reply.", cast.name(failed.GetCoordinates().GetMember()))
		if why := kit.OneLine(cmp.Or(failed.GetReasonWords(), failed.GetError(), failed.GetReason())); why != "" {
			item.text += " " + why
		}
		item.tone, item.thread = core.ToneError, roomsThread(failed.GetCoordinates().GetThread())
	case event.GetCancellation() != nil:
		stopped := event.GetCancellation()
		item.text = strings.TrimSpace(w.T("The reply from %s stopped.", cast.name(stopped.GetCoordinates().GetMember())) + " " +
			reason(stopped.GetReasonWords(), stopped.GetReason()))
		item.thread = roomsThread(stopped.GetCoordinates().GetThread())
	case event.GetDeferral() != nil:
		deferred := event.GetDeferral()
		item.text = strings.TrimSpace(w.T("The reply from %s waits.", cast.name(deferred.GetCoordinates().GetMember())) + " " +
			reason(deferred.GetReasonWords(), deferred.GetReason()))
		item.tone, item.thread = core.ToneWarn, roomsThread(deferred.GetCoordinates().GetThread())
	case event.GetCreation() != nil:
		made := event.GetCreation()
		item.text = w.T("%s made the room %s with %s.", roomsActor(w, actor), kit.OneLine(made.GetName()), cast.names(w, made.GetMembers()))
	case event.GetRenaming() != nil:
		item.text = w.T("%s renamed the room to %s.", roomsActor(w, actor), kit.OneLine(event.GetRenaming().GetName()))
	case event.GetDisbanding() != nil:
		item.text, item.tone = w.T("%s disbanded the room.", roomsActor(w, actor)), core.ToneWarn
	case event.GetHalt() != nil:
		item.text = w.T("%s stopped every reply.", roomsActor(w, actor))
	case event.GetActivity() != nil:
		activity := event.GetActivity()
		if activity.GetStatus() != "bounded" {
			return item, false
		}
		item.text = strings.TrimSpace(w.T("The discussion paused.") + " " + reason(activity.GetReasonWords(), activity.GetReason()))
		item.tone, item.thread = core.ToneWarn, roomsThread(activity.GetThread())
	case event.GetContinuation() != nil:
		goes := event.GetContinuation()
		item.text = w.T("%s let the discussion continue, continuation %d.", roomsActor(w, actor), goes.GetGrant())
		item.thread = roomsThread(goes.GetThread())
	case event.GetOutage() != nil:
		outage := event.GetOutage()
		item.text = strings.TrimSpace(w.T("Replies could not be prepared.") + " " +
			kit.OneLine(cmp.Or(outage.GetReasonWords(), outage.GetError(), outage.GetReason())))
		item.tone = core.ToneError
	case event.GetClaim() != nil:
		claim := event.GetClaim()
		if claim.GetPromoted() {
			item.text = w.T("%s hosts the room from its copy, at epoch %d.", claim.GetAuthority(), claim.GetEpoch())
			if why := kit.OneLine(claim.GetReason()); why != "" {
				item.text += " " + why
			}
		} else {
			item.text = w.T("%s took over hosting from %s, at epoch %d.", claim.GetAuthority(), claim.GetPrevious(), claim.GetEpoch())
		}
		item.tone = core.ToneWarn
	case event.GetLoss() != nil:
		loss := event.GetLoss()
		item.text = w.T("%s took the room over from %s, at epoch %d.", loss.GetAuthority(), loss.GetPrevious(), loss.GetEpoch())
		item.tone = core.ToneWarn
	case event.GetSettings() != nil:
		item.text = roomsSettingsLine(w, cast, actor, event.GetSettings())
	case event.GetMembership() != nil:
		item.text = roomsMembersLine(w, actor, event.GetMembership())
	case event.GetRouted() != nil:
		routed := event.GetRouted()
		switch {
		case routed.GetFallback():
			item.text = w.T("Choosing who answers failed, so every member answers.")
		case routed.GetEveryone():
			item.text = w.T("Every member answers.")
		default:
			item.text = w.T("The room asked %s to answer.", cast.names(w, routed.GetMembers()))
		}
		item.thread = roomsThread(routed.GetThread())
	case event.GetAssignment() != nil:
		assigned := event.GetAssignment()
		if assigned.GetFallback() {
			item.text = w.T("The lead %s answers the message directly.", cast.name(assigned.GetLead()))
		} else {
			item.text = w.T("The lead %s asked %s to answer.", cast.name(assigned.GetLead()), cast.names(w, assigned.GetMembers()))
		}
		item.thread = roomsThread(assigned.GetThread())
	case event.GetTools() != nil:
		standalone := event.GetTools()
		item.text = strings.TrimSpace(cast.name(standalone.GetMember()) + " " + roomsToolsLine(w, standalone))
	default:
		item.text = event.GetKind()
	}
	return item, true
}

// roomsToolsLine returns which tool calls a member made for a reply, in one line, and nothing without any.
func roomsToolsLine(w *lang.Language, used *roomsv1.Tools) string {
	if len(used.GetTools()) == 0 && used.GetOmitted() == 0 {
		return ""
	}
	calls := make([]string, 0, len(used.GetTools())+1)
	for _, call := range used.GetTools() {
		text := kit.OneLine(call.GetName())
		var notes []string
		if call.GetFailed() {
			notes = append(notes, w.T("failed"))
		}
		if seconds := call.GetSeconds(); seconds > 0 {
			notes = append(notes, kit.Took(time.Duration(seconds*float64(time.Second))))
		}
		if len(notes) > 0 {
			text += " (" + strings.Join(notes, ", ") + ")"
		}
		calls = append(calls, text)
	}
	if n := int(used.GetOmitted()); n > 0 {
		calls = append(calls, w.T("%d more", n))
	}
	return w.T("used %s", w.List(calls...))
}

// roomsSettingsLine returns a settings change in a room and its author in one line.
func roomsSettingsLine(w *lang.Language, cast roomsCast, actor *roomsv1.Actor, set *roomsv1.ContextSet) string {
	var parts []string
	switch {
	case set.GetRouting() == "lead" && set.GetLead() != "":
		parts = append(parts, w.T("%s leads and picks who answers", cast.name(set.GetLead())))
	case set.GetRouting() != "":
		parts = append(parts, roomsRouting(w, set.GetRouting()))
	}
	if purpose := kit.OneLine(set.GetPurpose()); purpose != "" {
		parts = append(parts, w.T("the purpose is %s", purpose))
	} else {
		parts = append(parts, w.T("no purpose is set"))
	}
	if strings.TrimSpace(set.GetNotes()) != "" {
		parts = append(parts, w.T("shared notes are set"))
	}
	return w.T("%s changed the room settings: %s.", roomsActor(w, actor), w.List(parts...))
}

// roomsMembersLine returns in one line who joined and who left a room at a change of members, and the change's author.
func roomsMembersLine(w *lang.Language, actor *roomsv1.Actor, change *roomsv1.MembersChanged) string {
	before, after := map[string]bool{}, map[string]bool{}
	for _, member := range change.GetPrevious() {
		before[member.GetId()] = true
	}
	var joined, left []string
	for _, member := range change.GetMembers() {
		after[member.GetId()] = true
		if !before[member.GetId()] {
			joined = append(joined, roomsMemberName(member))
		}
	}
	for _, member := range change.GetPrevious() {
		if !after[member.GetId()] {
			left = append(left, roomsMemberName(member))
		}
	}
	var parts []string
	if len(joined) > 0 {
		parts = append(parts, w.T("%s joined", w.List(joined...)))
	}
	if len(left) > 0 {
		parts = append(parts, w.T("%s left", w.List(left...)))
	}
	if len(parts) == 0 {
		return w.T("%s changed the members.", roomsActor(w, actor))
	}
	return w.T("%s changed the members: %s.", roomsActor(w, actor), w.List(parts...))
}

// roomsEstimate guesses how many rows a feed row takes at width cells, before it is measured.
func roomsEstimate(it roomsItem, width int) int {
	width = max(20, width-4)
	rows := it.gap
	for _, line := range strings.Split(it.text, "\n") {
		rows += 1 + len(line)/width
	}
	if it.head {
		rows++
	}
	rows += len(it.files)
	if it.to != "" {
		rows++
	}
	if it.tools != "" {
		rows++
	}
	return max(1, rows)
}

// roomsEntryProps are a feed row's inputs.
type roomsEntryProps struct {
	// item is the row, and chosen marks the row the keys act on
	item   roomsItem
	chosen bool
	// pick chooses the row
	pick func()
	// link opens an address a member's reply links to
	link func(address string)
}

// roomsEntry draws one feed row. It draws again only when what it shows changed.
var roomsEntry = m.Memo(func(c *m.Ctx, p roomsEntryProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	it := p.item
	var rows []m.Node
	switch it.kind {
	case roomsMore:
		rows = append(rows, m.Text(it.text, kit.Line().FGColor(th.Primary)))
	case roomsReading:
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: it.text}))
	case roomsStart:
		rows = append(rows, m.Text(it.text, kit.Line().FGColor(kit.Faint(th))))
	case roomsNoted:
		ink := th.FGSecondary
		if it.tone != core.ToneInfo {
			ink = kit.Tone(th, it.tone)
		}
		line := []m.Node{
			m.Text("·", m.NewStyle().W(1).Fixed().FGColor(ink)),
			m.Text(kit.Clean(it.text), m.NewStyle().Flex(1).MinW(0).FGColor(ink).WrapMode(m.WrapWord)),
		}
		if it.thread != "" {
			line = append(line, m.Text(w.As("place", "in %s", it.thread), kit.Line().FGColor(kit.Faint(th))))
		}
		line = append(line, m.Text(roomsClock(w, it.at), kit.Line().FGColor(kit.Faint(th))))
		rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, line...))
	default:
		if it.head {
			name := kit.Line().Bold().FGColor(th.FGHighlight).Shrink(1).MinW(4)
			if it.mine {
				name = name.FGColor(th.Primary)
			}
			head := []m.Node{m.Text(it.who, name)}
			if it.handle != "" {
				head = append(head, m.Text("@"+it.handle, kit.Line().FGColor(kit.Faint(th)).Shrink(1).MinW(0)))
			}
			if it.thread != "" {
				head = append(head, m.Text(w.As("place", "in %s", it.thread), kit.Line().FGColor(th.FGSecondary)))
			}
			head = append(head, m.Spacer(), m.Text(roomsClock(w, it.at), kit.Line().FGColor(kit.Faint(th))))
			rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)}, head...))
		}
		if text := strings.TrimSpace(it.text); text != "" {
			var body m.Node
			if it.markdown {
				body = m.Markdown(m.MarkdownProps{Content: text, SoftWrapCode: true, OnLinkClick: p.link, Style: m.NewStyle().WPct(100)})
			} else {
				body = m.Text(kit.Clean(text), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord))
			}
			if it.mine {
				body = m.Surface(m.SurfaceProps{Elevation: 1, Borderless: true, Rounded: m.RadiusMD, Style: m.NewStyle().WPct(100).PadXY(2, 0).Col()},
					body)
			}
			rows = append(rows, body)
		}
		for n, file := range it.files {
			rows = append(rows, m.Row(m.Props{Key: "file:" + strconv.Itoa(n), Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)},
				m.Text(kit.OneLine(file.GetName()), kit.Line().FGColor(th.Primary).Shrink(1).MinW(4)),
				m.Text(roomsFileNote(w, file), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			))
		}
		if it.to != "" {
			rows = append(rows, m.Text(w.T("for %s", it.to), kit.Line().FGColor(th.FGSecondary)))
		}
		if it.tools != "" {
			rows = append(rows, m.Text(it.tools, m.NewStyle().FGColor(kit.Faint(th)).Italic().WrapMode(m.WrapWord)))
		}
	}
	mark := m.NewStyle().W(1).Fixed()
	if p.chosen {
		mark = mark.BGColor(th.Primary)
	}
	return m.Row(m.Props{Style: m.NewStyle().WPct(100).MaxW(roomsMeasure).PadTRBL(it.gap, 0, 0, 0), OnClick: func(*m.MouseEvent) { p.pick() }},
		m.Box(m.Props{Style: mark}),
		m.Col(m.Props{Style: m.NewStyle().Flex(1).MinW(0).PadXY(1, 0)}, rows...),
	)
}, func(a, b roomsEntryProps) bool { return a.chosen == b.chosen && a.item.same(b.item) })

// roomsFileNote returns the size and the kind of a file a message carries.
func roomsFileNote(w *lang.Language, file *roomsv1.File) string {
	parts := []string{w.Size(float64(file.GetSize()))}
	if mime := file.GetMime(); mime != "" {
		parts = append(parts, mime)
	}
	return strings.Join(parts, "  ·  ")
}
