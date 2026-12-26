package views

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	roomsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// roomsView lists the profile's rooms, and opens one as a live group chat.
func roomsView() View {
	return View{
		Target: "rooms", Title: "Rooms", About: "Group chats where several profiles answer you together",
		Group: GroupChannels, Words: "room group chat members discussion team share peer thread approval",
		Render: func(open Open) m.Node { return roomsPage(open) },
	}
}

// roomsListed is the room list the view keeps.
type roomsListed struct {
	// rooms are the room summaries in the order the view lists them
	rooms []*roomsv1.Room
	// problem says why the list could not be followed, empty while it can
	problem string
}

// roomsOpened is the room the view shows as its conversation, and the draft and files it opens on.
type roomsOpened struct {
	// id is the room's ID, empty while the view shows the list
	id string
	// draft is text to put into the message field
	draft string
	// files opens the room's files at once
	files bool
}

// roomsAsked is what the view was opened with: a /rooms verb, the room it names, and the words after the room.
type roomsAsked struct {
	// verb is the /rooms verb, "show" for a bare room
	verb string
	// room is the room's ID or name
	room string
	// rest are the words after the room, and text is the same part as typed
	rest []string
	text string
}

// roomsPage draws the profile's rooms and what each is doing, and opens the room the user picks as its conversation.
var roomsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	caps := kit.UseLoad(c, roomsLimits, nil)
	act := roomsUseAct(c)
	listed, ready := kit.UseFollow(c, roomsFollow)
	asked := m.UseMemo(c, func() roomsAsked { return roomsParse(open.Argument) }, open.Argument)
	chosen, setChosen := m.UseState(c, "")
	opened, setOpened := m.UseState(c, roomsOpened{})
	acted := m.UseRef(c, false)

	found := roomsFind(listed.rooms, asked.room)
	picked := cmp.Or(chosen, found.GetId())
	var current *roomsv1.Room
	for _, room := range listed.rooms {
		if room.GetId() == picked {
			current = room
		}
	}
	full := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*roomsv1.StateResponse, error) {
		if picked == "" {
			return nil, nil
		}
		return roomsService(conn).State(ctx, &roomsv1.StateRequest{Room: picked, Disbanded: true})
	}, nil, picked)
	// The selected room refreshes in place when its live summary updates.
	seenRoom := m.UseRef(c, (*roomsv1.Room)(nil))
	m.UseEffect(c, func() m.Cleanup {
		prev := seenRoom.Current
		seenRoom.Current = current
		if prev != nil && current != nil && prev.GetId() == current.GetId() && prev != current {
			full.Reload()
		}
		return nil
	}, current)

	enter := func(to roomsOpened) {
		setChosen(to.id)
		setOpened(to)
	}
	create := func(words []string) {
		act.create(words, func(id string) { enter(roomsOpened{id: id}) })
	}

	// The view acts once on the verb it opened with, as soon as the room list arrived.
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !ready {
			return nil
		}
		acted.Current = true
		switch asked.verb {
		case "limits":
			act.about()
			return nil
		case "new":
			create(asked.rest)
			return nil
		case "", "list":
			return nil
		}
		if found == nil {
			if asked.room != "" {
				act.app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Rooms"), Text: w.T("No room is called %s.", asked.room), Key: "rooms-missing"})
			}
			return nil
		}
		id := found.GetId()
		switch asked.verb {
		case "log", "uploads", "withdraw", "stop", "continue", "retry", "discard", "approve", "deny":
			enter(roomsOpened{id: id})
		case "send":
			enter(roomsOpened{id: id, draft: asked.text})
		case "files":
			enter(roomsOpened{id: id, files: true})
		case "rename":
			act.rename(found)
		case "settings":
			act.settings(found)
		case "members":
			act.members(found)
		case "disband":
			act.disband(found)
		case "share", "unshare":
			act.share(found)
		case "replica", "promote", "demote", "work":
			act.hosting(found)
		}
		return nil
	}, ready)

	if opened.id != "" {
		var summary *roomsv1.Room
		for _, room := range listed.rooms {
			if room.GetId() == opened.id {
				summary = room
			}
		}
		back := opened.id
		return m.Box(m.Props{Key: "room:" + opened.id, Style: kit.Fill()},
			roomsRoom(roomsRoomProps{id: opened.id, summary: summary, caps: caps.Value, draft: opened.draft, files: opened.files,
				close: func() {
					setChosen(back)
					setOpened(roomsOpened{})
				}}))
	}

	live, waiting := 0, 0
	for _, room := range listed.rooms {
		if room.GetDisbanded() == nil {
			live++
			waiting += int(room.GetStatus().GetWaiting())
		}
	}
	note := w.N(live, "%d room", "%d rooms", live)
	if waiting > 0 {
		note += "  ·  " + w.N(waiting, "%d waits for you", "%d wait for you", waiting)
	}
	if caps.Ready && !caps.Value.GetDriver() {
		note += "  ·  " + w.T("replies wait")
	}
	browse := kit.Browse(kit.BrowseProps[*roomsv1.Room]{
		Page: kit.PageProps{
			Title: w.T("Rooms"), Note: note, Close: open.Close, Busy: act.run.Busy || caps.Loading && caps.Ready,
			Actions: []kit.Action{
				{Key: "n", Title: w.T("new"), Run: func() { create(nil) }},
				{Key: "l", Title: w.T("limits"), Run: act.about},
				{Key: "s", Title: w.T("settings"), Run: func() { act.nav.Setting("rooms") }},
				{Key: ":", Title: w.T("command"), Run: act.command},
				{Key: "R", Title: w.T("refresh"), Run: func() {
					caps.Reload()
					full.Reload()
				}},
			},
		},
		ID:     "rooms",
		Items:  listed.rooms,
		Choose: picked,
		Chosen: func(room *roomsv1.Room) { setChosen(room.GetId()) },
		Empty: kit.EmptyProps{Loading: !ready, Problem: listed.problem, Title: w.T("No rooms yet"),
			About:  w.T("A room is a group chat where several profiles answer you together, each in turn."),
			Action: &kit.Action{Title: w.T("New room"), Run: func() { create(nil) }}},
		Row: func(room *roomsv1.Room) kit.Row { return roomsRow(w, room) },
		Detail: func(room *roomsv1.Room) m.Node {
			state := full.Value
			if state.GetRoom().GetId() != room.GetId() {
				state = nil
			}
			return roomsDetail(th, w, room, state, caps.Value)
		},
		Actions: func(room *roomsv1.Room) []kit.Action {
			id := room.GetId()
			acts := []kit.Action{{Key: "enter", Title: w.T("open"), Main: true, Run: func() { enter(roomsOpened{id: id}) }}}
			state := full.Value
			if state.GetRoom().GetId() != id {
				state = nil
			}
			acts = append(acts, act.actions(room, state)...)
			return append(acts, kit.Action{Key: "c", Title: w.T("copy ID"), Quiet: true, Run: func() { act.copy(id) }})
		},
	})
	// The list chooses the room the view was opened with once the rooms arrived, so it mounts again then.
	return m.Box(m.Props{Key: "list:" + roomsFlag(ready), Style: kit.Fill()}, browse)
})

// roomsFlag returns "on" for true and "off" for false, for a key that changes with a flag.
func roomsFlag(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// roomsService returns the rooms service of conn.
func roomsService(conn core.Conn) roomsv1connect.RoomsServiceClient {
	return roomsv1connect.NewRoomsServiceClient(conn)
}

// roomsLimits reads this icebath's room limits and the profiles a new room seats.
func roomsLimits(ctx context.Context, conn core.Conn) (*roomsv1.CapabilitiesResponse, error) {
	return roomsService(conn).Capabilities(ctx, &roomsv1.CapabilitiesRequest{})
}

// roomsFollow follows the profile's rooms, disbanded rooms with kept logs among them, and calls each with them in list order.
func roomsFollow(ctx context.Context, app *core.App, each func(roomsListed)) func() {
	client := app.Client()
	if client == nil {
		return nil
	}
	var mu sync.Mutex
	held := map[string]*roomsv1.Room{}
	follower := client.FollowRooms(ctx, &roomsv1.WatchRequest{Disbanded: true}, func(answer *roomsv1.WatchResponse) {
		mu.Lock()
		for _, change := range answer.GetChanges() {
			switch {
			case change.GetGone():
				delete(held, change.GetRoom())
			case change.GetSummary() != nil:
				held[change.GetRoom()] = change.GetSummary()
			}
		}
		rooms := roomsSorted(held)
		mu.Unlock()
		each(roomsListed{rooms: rooms})
	}, icebath.FollowOptions{})
	go func() {
		<-follower.Done()
		if err := follower.Err(); err != nil && ctx.Err() == nil {
			mu.Lock()
			rooms := roomsSorted(held)
			mu.Unlock()
			each(roomsListed{rooms: rooms, problem: app.Say(err)})
		}
	}()
	return follower.Stop
}

// roomsSorted returns the rooms in list order: live rooms hosted here, live rooms another icebath hosts, live copies, then disbanded
// rooms, each group with the latest change first.
func roomsSorted(held map[string]*roomsv1.Room) []*roomsv1.Room {
	rooms := slices.Collect(maps.Values(held))
	slices.SortFunc(rooms, func(a, b *roomsv1.Room) int {
		return cmp.Or(cmp.Compare(roomsPlace(a), roomsPlace(b)), roomsTime(b.GetUpdated()).Compare(roomsTime(a.GetUpdated())),
			cmp.Compare(a.GetId(), b.GetId()))
	})
	return rooms
}

// roomsPlace returns where a room's group comes in the list.
func roomsPlace(room *roomsv1.Room) int {
	switch {
	case room.GetDisbanded() != nil:
		return 3
	case room.GetReplica():
		return 2
	case !room.GetHere():
		return 1
	}
	return 0
}

// roomsGroup returns the list heading for a room's group.
func roomsGroup(w *lang.Language, room *roomsv1.Room) string {
	switch roomsPlace(room) {
	case 3:
		return w.T("Disbanded")
	case 2:
		return w.T("Shared with you")
	case 1:
		return w.T("Hosted elsewhere")
	}
	return w.T("Hosted here")
}

// roomsTime returns ts in local time, or the zero time without a timestamp.
func roomsTime(ts *timestamppb.Timestamp) time.Time {
	return kit.At(ts)
}

// roomsSince returns how long ago ts was, and nothing without a timestamp.
func roomsSince(w *lang.Language, ts *timestamppb.Timestamp) string {
	return kit.Since(w, roomsTime(ts))
}

// roomsClock returns when at was: the time of day today, and the date with the time before today.
func roomsClock(w *lang.Language, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	now, local := time.Now(), at.Local()
	if now.Year() == local.Year() && now.YearDay() == local.YearDay() {
		return w.Clock(local)
	}
	return w.When(local)
}

// roomsMemberName returns what a member is called.
func roomsMemberName(member *roomsv1.Member) string {
	return kit.OneLine(cmp.Or(member.GetName(), member.GetHandle(), member.GetProfile(), member.GetPeerProfile(), member.GetId()))
}

// roomsMemberFrom returns where a member answers from: the local profile, or the profile on a peer.
func roomsMemberFrom(w *lang.Language, member *roomsv1.Member) string {
	if member.GetPeer() == "" {
		return member.GetProfile()
	}
	return w.As("member and peer", "%s on %s", cmp.Or(member.GetPeerProfile(), w.T("the default profile")), member.GetPeer())
}

// roomsMemberWhere returns a member's handle and where it answers from, without the profile when it matches the handle.
func roomsMemberWhere(w *lang.Language, member *roomsv1.Member) string {
	handle, from := "@"+member.GetHandle(), roomsMemberFrom(w, member)
	if member.GetHandle() == "" {
		return from
	}
	if from == "" || strings.EqualFold(from, member.GetHandle()) {
		return handle
	}
	return handle + "  " + from
}

// roomsMemberLabel returns a member's name with its handle, and the peer it answers on.
func roomsMemberLabel(w *lang.Language, member *roomsv1.Member) string {
	label := roomsMemberName(member)
	if handle := member.GetHandle(); handle != "" && !strings.EqualFold(handle, label) {
		label += " (@" + handle + ")"
	}
	if peer := member.GetPeer(); peer != "" {
		label = w.As("member and peer", "%s on %s", label, peer)
	}
	return label
}

// roomsNames returns the names of a room's members as one list.
func roomsNames(w *lang.Language, members []*roomsv1.Member) string {
	names := make([]string, 0, len(members))
	for _, member := range members {
		names = append(names, roomsMemberName(member))
	}
	return w.List(names...)
}

// roomsState returns what a room is doing in a word or two, the tone its health takes, and whether replies run.
func roomsState(w *lang.Language, room *roomsv1.Room) (string, core.Tone, bool) {
	status := room.GetStatus()
	switch {
	case room.GetDisbanded() != nil:
		return w.T("disbanded"), core.ToneInfo, false
	case status.GetStalled():
		return w.T("stalled"), core.ToneError, false
	case status.GetError() != "":
		return w.T("failing"), core.ToneError, status.GetWorking()
	case status.GetWaiting() > 0:
		return w.N(int(status.GetWaiting()), "%d waits for you", "%d wait for you", int(status.GetWaiting())), core.ToneWarn, false
	case status.GetBlocked():
		return w.T("held up"), core.ToneWarn, true
	case status.GetWorking():
		return w.T("replying"), core.ToneGood, true
	}
	return "", core.ToneInfo, false
}

// roomsRow returns how a room reads in the list: its name, its members, and what it is doing.
func roomsRow(w *lang.Language, room *roomsv1.Room) kit.Row {
	state, tone, busy := roomsState(w, room)
	find := []string{room.GetId(), room.GetHome()}
	for _, member := range room.GetMembers() {
		find = append(find, member.GetHandle(), member.GetProfile(), member.GetPeer())
	}
	return kit.Row{
		Key: room.GetId(), Title: kit.OneLine(cmp.Or(room.GetName(), room.GetId())), Note: roomsNames(w, room.GetMembers()),
		Badge: cmp.Or(state, roomsSince(w, room.GetUpdated())), Tone: tone, Busy: busy, Plain: tone == core.ToneInfo && !busy,
		Group: roomsGroup(w, room), Find: strings.Join(find, " "), Dim: room.GetDisbanded() != nil,
	}
}

// roomsStatusWord returns how a reply status reads.
func roomsStatusWord(w *lang.Language, status string) string {
	switch status {
	case "queued":
		return w.T("queued")
	case "running":
		return w.T("replying")
	case "stopping":
		return w.T("stopping")
	case "indeterminate":
		return w.T("outcome unknown")
	case "deferred":
		return w.T("deferred")
	case "settled":
		return w.T("answered")
	case "failed":
		return w.T("failed")
	case "cancelled":
		return w.T("stopped")
	}
	return status
}

// roomsCounts returns how many of a room's replies are in each status, the busiest first.
func roomsCounts(w *lang.Language, counts map[string]int32) string {
	statuses := slices.Sorted(maps.Keys(counts))
	slices.SortStableFunc(statuses, func(a, b string) int { return cmp.Compare(counts[b], counts[a]) })
	parts := make([]string, 0, len(statuses))
	for _, status := range statuses {
		if counts[status] > 0 {
			parts = append(parts, w.Number(counts[status])+" "+roomsStatusWord(w, status))
		}
	}
	return strings.Join(parts, "  ·  ")
}

// roomsRouting returns how a way of choosing who answers reads.
func roomsRouting(w *lang.Language, mode string) string {
	switch mode {
	case "everyone":
		return w.T("Every member answers")
	case "lead":
		return w.T("The lead picks who answers")
	case "auto":
		return w.T("The room picks who answers")
	}
	return mode
}

// roomsDetail draws what a room is and how it is doing. state is the room's whole state, nil until it was read.
func roomsDetail(th m.Theme, w *lang.Language, room *roomsv1.Room, state *roomsv1.StateResponse, caps *roomsv1.CapabilitiesResponse) m.Node {
	if whole := state.GetRoom(); whole != nil {
		room = whole
	}
	status := room.GetStatus()
	words, tone, _ := roomsState(w, room)
	host := w.T("This icebath")
	switch {
	case room.GetReplica():
		host = w.T("%s, which shares a copy with you", cmp.Or(room.GetHome(), room.GetAuthority()))
	case !room.GetHere():
		host = w.T("Another icebath, %s", room.GetAuthority())
	}
	about := roomsNames(w, room.GetMembers())
	if purpose := kit.OneLine(state.GetSettings().GetPurpose()); purpose != "" {
		about = purpose
	}
	facts := []kit.Fact{
		{Name: w.T("State"), Value: cmp.Or(words, w.T("idle")), Tone: tone},
		{Name: w.T("Replies"), Value: roomsCounts(w, status.GetCounts())},
		{Name: w.T("Who answers"), Value: roomsRouting(w, state.GetSettings().GetRouting())},
		{Name: w.T("Host"), Value: host},
		{Name: w.T("Epoch"), Value: roomsAbove(w, room.GetEpoch(), 1)},
		{Name: w.T("Created"), Value: roomsClock(w, roomsTime(room.GetCreated()))},
		{Name: w.T("Last change"), Value: roomsSince(w, room.GetUpdated())},
		{Name: w.T("Disbanded"), Value: roomsClock(w, roomsTime(room.GetDisbanded()))},
		{Name: w.T("Last sync"), Value: roomsSince(w, room.GetSynced())},
		{Name: w.T("Waiting changes"), Value: roomsAbove(w, int64(room.GetQueued()), 0), Tone: core.ToneWarn},
		{Name: w.T("Room ID"), Value: room.GetId(), Code: true},
	}
	if room.GetHere() && room.GetDisbanded() == nil && caps != nil && !caps.GetDriver() {
		facts = append(facts, kit.Fact{Name: w.T("Replies here"), Value: w.T("The rooms service is not running, so member replies wait."),
			Tone: core.ToneWarn})
	}
	members := make([]m.Node, 0, len(room.GetMembers()))
	for _, member := range room.GetMembers() {
		dot, doing := roomsDoing(w, member, status)
		if room.GetDisbanded() != nil {
			// The members of a disbanded room do nothing more, so their marks stay grey.
			dot, doing = core.ToneInfo, ""
		}
		members = append(members, m.Row(m.Props{Key: member.GetId(), Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Dot(th, dot),
			m.Text(roomsMemberName(member), kit.Line().FGColor(th.FG).Shrink(1).MinW(4)),
			m.Text(cmp.Or(doing, roomsMemberWhere(w, member)), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
		))
	}
	var waits []string
	cast := roomsCastOf(state, nil)
	for _, ask := range status.GetApprovals() {
		if ask.GetChoice() == "" {
			waits = append(waits, roomsAsking(w, ask, cast.name(ask.GetMember())))
		}
	}
	for _, pending := range status.GetPending() {
		waits = append(waits, roomsPendingWords(w, pending, cast.name(pending.GetMember())))
	}
	if pause := status.GetPause(); pause.GetPaused() {
		waits = append(waits, w.T("The discussion paused at its limit."))
	}
	shares := make([]string, 0, len(room.GetShares()))
	for _, share := range room.GetShares() {
		shares = append(shares, roomsShareWords(w, share))
	}
	var problem m.Node
	if said := status.GetError(); said != "" {
		problem = m.Text(kit.Clean(said), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.OneLine(cmp.Or(room.GetName(), room.GetId())), about),
		problem,
		kit.Facts(facts),
		kit.Part(th, w.T("Members"), members...),
		kit.Part(th, w.T("Waiting for you"), kit.Items(th, core.ToneWarn, waits...)),
		kit.Part(th, w.T("Shared with"), kit.Items(th, core.ToneInfo, shares...)),
	)
}

// roomsAbove returns n in digits while it is above least, and nothing otherwise.
func roomsAbove(w *lang.Language, n, least int64) string {
	if n <= least {
		return ""
	}
	return w.Number(n)
}

// roomsDoing returns what a member does right now and its tone, from the room's status: whether it replies, waits for the user, or
// cannot be reached. An idle member gets an empty text.
func roomsDoing(w *lang.Language, member *roomsv1.Member, status *roomsv1.Status) (core.Tone, string) {
	id := member.GetId()
	for _, ask := range status.GetApprovals() {
		if ask.GetMember() == id && ask.GetChoice() == "" {
			return core.ToneWarn, w.T("waits for your approval")
		}
	}
	for _, task := range status.GetTasks() {
		if task.GetMember() != id {
			continue
		}
		switch task.GetStatus() {
		case "running":
			if tool := task.GetTool(); tool != "" {
				return core.ToneGood, w.T("replying, using %s", tool)
			}
			return core.ToneGood, w.T("replying")
		case "queued":
			return core.ToneInfo, w.T("queued to reply")
		case "stopping", "indeterminate", "deferred":
			return core.ToneWarn, roomsStatusWord(w, task.GetStatus())
		}
	}
	switch member.GetLink() {
	case "unavailable":
		return core.ToneError, cmp.Or(kit.OneLine(member.GetLinkError()), w.T("cannot be reached"))
	case "reauthorize":
		return core.ToneWarn, cmp.Or(kit.OneLine(member.GetLinkError()), w.T("needs a new grant"))
	case "ready":
		return core.ToneGood, ""
	}
	return core.ToneInfo, ""
}

// roomsAsking returns what an approval prompt asks, in one line.
func roomsAsking(w *lang.Language, ask *roomsv1.Approval, who string) string {
	switch {
	case ask.GetCommand() != "":
		return w.T("%s asks to run %s", who, kit.OneLine(ask.GetCommand()))
	case ask.GetTitle() != "":
		return w.T("%s asks: %s", who, kit.OneLine(ask.GetTitle()))
	}
	return w.T("%s waits for your approval", who)
}

// roomsPendingWords returns what a pending item waits for, in one line.
func roomsPendingWords(w *lang.Language, pending *roomsv1.Pending, who string) string {
	var said string
	switch pending.GetStatus() {
	case "deferred":
		said = w.T("The reply from %s waits.", who)
	case "indeterminate":
		said = w.T("It is unknown whether %s replied.", who)
	case "stalled":
		said = w.T("Replies could not be prepared.")
	default:
		said = pending.GetStatus()
	}
	if why := kit.OneLine(cmp.Or(pending.GetReasonWords(), pending.GetReason())); why != "" {
		said += " " + why
	}
	return said
}

// roomsShareWords returns how a peer's copy of a room is doing, in one line.
func roomsShareWords(w *lang.Language, share *roomsv1.Share) string {
	said := share.GetPeer()
	switch {
	case share.GetRemoving():
		said = w.T("%s removes its copy", said)
	case share.GetSynced() == nil:
		said = w.T("%s, not synced yet", said)
	default:
		said = w.T("%s, synced to event %d %s", said, share.GetPushed(), roomsSince(w, share.GetSynced()))
	}
	if failed := kit.OneLine(share.GetError()); failed != "" {
		said += ": " + failed
	}
	return said
}

// roomsFind returns the room with the ID or the name word, a live room before a disbanded one, and nil when no room or more than one
// has it.
func roomsFind(rooms []*roomsv1.Room, word string) *roomsv1.Room {
	word = strings.TrimSpace(word)
	if word == "" {
		return nil
	}
	for _, room := range rooms {
		if room.GetId() == word {
			return room
		}
	}
	for _, disbanded := range []bool{false, true} {
		var named *roomsv1.Room
		for _, room := range rooms {
			if (room.GetDisbanded() != nil) == disbanded && strings.EqualFold(strings.TrimSpace(room.GetName()), word) {
				if named != nil {
					return nil
				}
				named = room
			}
		}
		if named != nil {
			return named
		}
	}
	return nil
}

// roomsParse reads the view's argument in /rooms grammar: a verb, then the room it acts on, then the rest. A bare word is a room's ID
// or name.
func roomsParse(argument string) roomsAsked {
	words, ends := roomsWords(argument)
	if len(words) == 0 {
		return roomsAsked{}
	}
	verb := strings.ToLower(words[0])
	switch verb {
	case "list", "ls":
		return roomsAsked{verb: "list"}
	case "limits", "capabilities":
		return roomsAsked{verb: "limits"}
	case "new", "create":
		return roomsAsked{verb: "new", rest: words[1:]}
	case "peers":
		if len(words) < 2 {
			return roomsAsked{verb: "limits"}
		}
		verb = "share"
	case "context":
		verb = "settings"
	case "show", "log", "files", "uploads", "withdraw", "send", "stop", "continue", "retry", "discard", "approve", "deny", "rename",
		"settings", "members", "disband", "share", "unshare", "replica", "promote", "demote", "work":
	default:
		return roomsAsked{verb: "show", room: strings.TrimSpace(argument)}
	}
	if len(words) < 2 {
		return roomsAsked{verb: verb}
	}
	return roomsAsked{verb: verb, room: words[1], rest: words[2:], text: strings.TrimSpace(argument[ends[1]:])}
}

// roomsWords splits text into words the way a slash command splits them, a quoted phrase being one word, and returns with each word the
// offset right after it in text.
func roomsWords(text string) ([]string, []int) {
	var words []string
	var ends []int
	for at := 0; at < len(text); {
		for at < len(text) && (text[at] == ' ' || text[at] == '\t' || text[at] == '\n') {
			at++
		}
		if at >= len(text) {
			break
		}
		if quote := text[at]; quote == '"' || quote == '\'' {
			if end := strings.IndexByte(text[at+1:], quote); end >= 0 {
				words = append(words, text[at+1:at+1+end])
				at += end + 2
				ends = append(ends, at)
				continue
			}
		}
		end := at
		for end < len(text) && text[end] != ' ' && text[end] != '\t' && text[end] != '\n' {
			end++
		}
		words = append(words, text[at:end])
		ends = append(ends, end)
		at = end
	}
	return words, ends
}

// roomsAct is what every part of the rooms view acts through: the window, its words, the way around it and the clipboard.
type roomsAct struct {
	// app is the window, w the words it speaks, nav the way around it, and run how the view works on the server
	app *core.App
	w   *lang.Language
	nav kit.Nav
	run kit.Run
	// copy puts text on the clipboard
	copy func(text string)
}

// roomsUseAct returns what a rooms view component acts through.
func roomsUseAct(c *m.Ctx) roomsAct {
	clip := m.UseClipboard(c)
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	return roomsAct{app: app, w: w, nav: nav, run: run, copy: clip.Copy}
}

// actions returns what the user can do with a room: stop or continue its work, and change, share, hand over or disband it. state is
// the room's whole state, nil while the view knows only its summary.
func (a roomsAct) actions(room *roomsv1.Room, state *roomsv1.StateResponse) []kit.Action {
	w := a.w
	if whole := state.GetRoom(); whole != nil {
		room = whole
	}
	status := room.GetStatus()
	over := off(room.GetDisbanded() != nil, w.T("The room was disbanded."))
	changes := cmp.Or(over, off(!room.GetHere() && !room.GetReplica(), w.T("Another icebath hosts this room, so it changes there.")))
	var acts []kit.Action
	if pause := status.GetPause(); pause.GetPaused() {
		spent := pause.GetMost() > 0 && pause.GetGrants() >= pause.GetMost()
		discussion := pause.GetDiscussion()
		acts = append(acts, kit.Action{Key: "space", Title: w.T("continue"), Main: true,
			Off: cmp.Or(changes, off(spent, w.T("The discussion used every continuation it may have."))),
			Run: func() { a.resume(room, discussion) }})
	} else {
		// Stop has a button only while a reply runs, and its key says why it cannot stop anything otherwise.
		acts = append(acts, kit.Action{Key: "space", Title: w.T("stop"), Quiet: !status.GetWorking(),
			Off: cmp.Or(changes, off(!status.GetWorking(), w.T("No reply runs in the room."))), Run: func() { a.stop(room) }})
	}
	return append(acts,
		kit.Action{Key: "e", Title: w.T("edit"), Off: changes, Run: func() { a.settings(room) }},
		kit.Action{Key: "m", Title: w.T("members"),
			Off: cmp.Or(changes, off(status.GetWorking(), w.T("Members change while the room is idle. Stop its work first."))),
			Run: func() { a.members(room) }},
		kit.Action{Key: "f", Title: w.T("files"), Run: func() { a.files(room) }},
		kit.Action{Key: "r", Title: w.T("rename"), Off: changes, Run: func() { a.rename(room) }},
		kit.Action{Key: "p", Title: w.T("share"), Quiet: true,
			Off: cmp.Or(over, off(!room.GetHere(), w.T("Only the icebath that hosts a room shares it."))), Run: func() { a.share(room) }},
		kit.Action{Key: "w", Title: w.T("hosting"), Quiet: true, Run: func() { a.hosting(room) }},
		kit.Action{Key: "d", Title: w.T("disband"), Danger: true, Off: changes, Run: func() { a.disband(room) }},
	)
}

// stop stops every reply that runs or waits in room.
func (a roomsAct) stop(room *roomsv1.Room) {
	id, w := room.GetId(), a.w
	a.run.Do(w.T("Rooms"), func(ctx context.Context, conn core.Conn) error {
		stopped, err := roomsService(conn).Stop(ctx, &roomsv1.StopRequest{Room: id, Id: uuid.NewString()})
		if err == nil {
			n := int(stopped.GetStopped())
			a.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Rooms"), Text: w.N(n, "Stopped %d reply.", "Stopped %d replies.", n), Key: "rooms-stop"})
		}
		return err
	})
}

// resume continues the discussion of room that paused at its limit.
func (a roomsAct) resume(room *roomsv1.Room, discussion string) {
	id := room.GetId()
	a.run.Do(a.w.T("Rooms"), func(ctx context.Context, conn core.Conn) error {
		_, err := roomsService(conn).Continue(ctx, &roomsv1.ContinueRequest{Room: id, Discussion: discussion, RequestId: uuid.NewString()})
		return err
	})
}

// rename asks for a new name for room and gives it.
func (a roomsAct) rename(room *roomsv1.Room) {
	id, name, w := room.GetId(), room.GetName(), a.w
	a.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", kit.OneLine(name)), Value: name, Action: w.T("Rename"), Close: close,
			Submit: func(_ context.Context, to string) error {
				_, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*roomsv1.RenameResponse, error) {
					return roomsService(conn).Rename(ctx, &roomsv1.RenameRequest{Room: id, Name: strings.TrimSpace(to), Id: uuid.NewString()})
				})
				return err
			}})
	})
}

// disband asks whether to disband room for good, and disbands it.
func (a roomsAct) disband(room *roomsv1.Room) {
	id, name, w := room.GetId(), room.GetName(), a.w
	a.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Disband %s?", kit.OneLine(name)), Danger: true, Action: w.T("Disband"), Close: close,
			Detail: roomsNames(w, room.GetMembers()),
			About:  w.T("Every reply stops, the members' sessions end and the room takes no more messages. Its log stays readable for a while."),
			Run: func(context.Context) error {
				_, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*roomsv1.DisbandResponse, error) {
					return roomsService(conn).Disband(ctx, &roomsv1.DisbandRequest{Room: id})
				})
				return err
			}})
	})
}

// settings shows the form that changes the purpose, the shared notes and who answers in room.
func (a roomsAct) settings(room *roomsv1.Room) {
	a.nav.Ask(func(close func()) m.Node { return roomsSettings(roomsRoomDialog{room: room, close: close}) })
}

// members shows the form that changes who sits in room.
func (a roomsAct) members(room *roomsv1.Room) {
	a.nav.Ask(func(close func()) m.Node { return roomsMembers(roomsRoomDialog{room: room, close: close}) })
}

// share shows the peers room can be shared with, and shares or stops sharing it.
func (a roomsAct) share(room *roomsv1.Room) {
	a.nav.Ask(func(close func()) m.Node { return roomsShare(roomsRoomDialog{room: room, close: close}) })
}

// hosting shows who hosted room and what each host reported, with the ways to take a copy over or to give the room up.
func (a roomsAct) hosting(room *roomsv1.Room) {
	a.nav.Ask(func(close func()) m.Node { return roomsHost(roomsRoomDialog{room: room, close: close}) })
}

// files lists the files room's messages carried, and saves the file the user picks.
func (a roomsAct) files(room *roomsv1.Room) {
	a.nav.Ask(func(close func()) m.Node { return roomsFiles(roomsFilesProps{room: room, act: a, close: close}) })
}

// create shows the form for a new room, filled from words in /rooms new grammar, and calls made with the new room's ID.
func (a roomsAct) create(words []string, made func(id string)) {
	a.nav.Ask(func(close func()) m.Node {
		return roomsCreate(roomsCreateProps{words: words, made: made, close: close})
	})
}

// about shows this icebath's room limits, how rooms elsewhere reach this profile, and the peers sharing rooms.
func (a roomsAct) about() {
	a.nav.Ask(func(close func()) m.Node { return roomsAbout(roomsAboutProps{close: close}) })
}

// command asks for a /rooms command, runs it and shows what it says.
func (a roomsAct) command() {
	w := a.w
	a.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Run a rooms command"), About: w.T("Runs a /rooms command and shows what it says."),
			Hint: w.T("log <room> 50"), Action: w.As("verb", "Run"), Close: close,
			Submit: func(_ context.Context, typed string) error {
				words := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(typed), "/rooms"))
				said, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*roomsv1.CommandResponse, error) {
					return roomsService(conn).Command(ctx, &roomsv1.CommandRequest{Words: words, Session: a.app.Shown.Get().ID,
						RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				if output := strings.TrimSpace(said.GetOutput()); output != "" {
					a.nav.Ask(func(close func()) m.Node {
						return kit.Show(kit.ShowProps{Title: strings.TrimSpace("/rooms " + words), Prose: output, Failed: !said.GetOk(), Close: close})
					})
				}
				return nil
			}})
	})
}

// attach asks for a local file and uploads it to the room id, where it waits for the next message.
func (a roomsAct) attach(id string) {
	w := a.w
	a.nav.Ask(func(close func()) m.Node {
		return roomsPath(roomsPathProps{title: w.T("Attach a file"), start: a.app.Folder, close: close,
			about: w.T("The file waits in the room until your next message takes it along."),
			pick: func(ctx context.Context, path string) error {
				client := a.app.Client()
				if client == nil {
					return core.ErrOffline
				}
				_, err := client.UploadRoomFile(ctx, "", id, path)
				return err
			}})
	})
}

// save asks for a local folder and saves a file carried by a message in the room id.
func (a roomsAct) save(id string, file *roomsv1.File) {
	w, fileID, name := a.w, file.GetId(), kit.OneLine(file.GetName())
	a.nav.Ask(func(close func()) m.Node {
		return roomsPath(roomsPathProps{title: w.T("Save %s", name), start: a.app.Folder, folders: true, close: close,
			about: w.T("Pick the folder to save the file into."),
			pick: func(ctx context.Context, folder string) error {
				client := a.app.Client()
				if client == nil {
					return core.ErrOffline
				}
				path, err := client.SaveRoomFile(ctx, "", id, fileID, folder)
				if err == nil {
					a.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Rooms"), Text: w.T("Saved as %s.", kit.Tilde(path))})
				}
				return err
			}})
	})
}

// withdraw deletes an upload that waits for a message in the room id.
func (a roomsAct) withdraw(id, upload string) {
	a.run.Do(a.w.T("Rooms"), func(ctx context.Context, conn core.Conn) error {
		_, err := roomsService(conn).Withdraw(ctx, &roomsv1.WithdrawRequest{Room: id, Upload: upload})
		return err
	})
}

// approve answers an approval prompt in the room id with choice.
func (a roomsAct) approve(id string, ask *roomsv1.Approval, choice string) {
	request := &roomsv1.ApproveRequest{Room: id, Member: ask.GetMember(), Task: ask.GetTask(), Generation: ask.GetGeneration(),
		Request: ask.GetRequest(), Choice: choice, RequestId: uuid.NewString()}
	a.run.Do(a.w.T("Rooms"), func(ctx context.Context, conn core.Conn) error {
		_, err := roomsService(conn).Approve(ctx, request)
		return err
	})
}

// retry runs a deferred reply or a stalled preparation in the room id again.
func (a roomsAct) retry(id string, pending *roomsv1.Pending) {
	request := &roomsv1.RetryRequest{Room: id, Task: pending.GetTask(), Generation: pending.GetGeneration(), Cancels: pending.GetCancels(),
		RequestId: uuid.NewString()}
	a.run.Do(a.w.T("Rooms"), func(ctx context.Context, conn core.Conn) error {
		_, err := roomsService(conn).Retry(ctx, request)
		return err
	})
}

// discard asks whether to drop a waiting reply in the room id, and drops it.
func (a roomsAct) discard(id string, pending *roomsv1.Pending, who string) {
	w := a.w
	request := &roomsv1.DiscardRequest{Room: id, Task: pending.GetTask(), Generation: pending.GetGeneration(), Cancels: pending.GetCancels(),
		RequestId: uuid.NewString()}
	a.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Discard the reply from %s?", who), Danger: true, Action: w.T("Discard"), Close: close,
			About: w.T("The discussion continues without it, and the reply is lost."),
			Run: func(context.Context) error {
				_, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*roomsv1.DiscardResponse, error) {
					return roomsService(conn).Discard(ctx, request)
				})
				return err
			}})
	})
}

// event shows one feed row in the room id in full: what it says, the files it carried and the tools used for it.
func (a roomsAct) event(id string, item roomsItem) {
	a.nav.Ask(func(close func()) m.Node {
		return roomsEvent(roomsEventProps{room: id, item: item, act: a, close: close})
	})
}
