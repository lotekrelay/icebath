package rooms

import (
	"context"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// roster is the list of rooms.
type roster struct {
	rooms []*roomsv1.Room
}

// poked returns a channel that signals a follower's changes, and a function that sends the signal without blocking.
func poked() (chan struct{}, func()) {
	pokes := make(chan struct{}, 1)
	return pokes, func() {
		select {
		case pokes <- struct{}{}:
		default:
		}
	}
}

// useRooms follows the profile's rooms, including disbanded rooms if all is true.
func useRooms(c *state.Ctx, all bool) kit.Query[*roster] {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(*roster)) error {
		pokes, poke := poked()
		f := env.Client.FollowRooms(ctx, &roomsv1.WatchRequest{Disbanded: all}, func(*roomsv1.WatchResponse) { poke() }, icebath.FollowOptions{})
		for {
			select {
			case <-pokes:
				emit(&roster{rooms: f.Rooms()})
			case <-f.Done():
				if ctx.Err() != nil {
					return nil
				}
				return f.Err()
			}
		}
	}, all)
}

// roomsProps are the props of roomsTab.
type roomsProps struct {
	all    bool // Includes disbanded rooms
	setAll func(bool)
}

// roomsTab lists the rooms and stays current while it is open.
var roomsTab = component.New(func(c *state.Ctx, props roomsProps) element.Node {
	env := kit.Use(c)
	past := kit.Action{Label: kit.T("Show disbanded rooms"), Key: "v", Do: func() { props.setAll(true) }}
	if props.all {
		past = kit.Action{Label: kit.T("Hide disbanded rooms"), Key: "v", Do: func() { props.setAll(false) }}
	}
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("In a room, several profiles answer you together. Each reads what the others say."),
		Actions: []kit.Action{
			{Label: kit.T("New room"), Key: "a", Primary: true, Do: func() {
				env.Push(kit.T("New room"), newRoom(newRoomProps{cancel: func() { env.Back() }, done: func(id string) {
					env.Back()
					env.Push(kit.T("Room"), roomPage(roomProps{id: id, tab: tabTalk}))
				}}))
			}},
			past,
			{Label: kit.T("Page by page"), Key: "p", Do: func() {
				env.Push(kit.T("Rooms, page by page"), paged(pagedProps{nth: 1, all: props.all}))
			}},
		},
	}, kit.Load(useRooms(c, props.all), func(r *roster) element.Node { return focused(roomTable(r.rooms)) }))
})

// roomTable is a table of rooms with the actions for the selected room.
func roomTable(rooms []*roomsv1.Room) element.Node {
	return roomRows(rooms)
}

var roomRows = component.New(func(c *state.Ctx, rooms []*roomsv1.Room) element.Node {
	env := kit.Use(c)
	return kit.Table(kit.TableProps[*roomsv1.Room]{
		Label: kit.T("Rooms"), Items: rooms, Key: (*roomsv1.Room).GetId, Filter: len(rooms) > 10,
		Empty: kit.T("There are no rooms yet. Create a room with two or more profiles and ask them something together."),
		Columns: []kit.Column[*roomsv1.Room]{
			{Title: kit.T("Name"), Width: style.Fr(2), Text: (*roomsv1.Room).GetName},
			{Title: kit.T("Members"), Width: style.Fr(3), Quiet: true, Text: func(r *roomsv1.Room) string { return list(memberNames(r.GetMembers())) }},
			{Title: kit.T("Host"), Width: 12, Quiet: true, Text: hostName},
			{Title: kit.T("Status"), Width: 17, Text: func(r *roomsv1.Room) string { said, _ := standing(r); return said },
				Tone: func(r *roomsv1.Room) style.Tone { _, tone := standing(r); return tone }},
			{Title: kit.T("Changed"), Width: 14, Quiet: true, Text: func(r *roomsv1.Room) string { return short(r.GetUpdated()) }},
		},
		OnOpen: func(r *roomsv1.Room) { env.Push(r.GetName(), roomPage(roomProps{id: r.GetId(), tab: tabTalk})) },
		Actions: func(r *roomsv1.Room) []kit.Action {
			return []kit.Action{
				stopAction(env, r),
				renameAction(env, r),
				{Label: kit.T("Show details"), Key: "i", Do: func() { env.Push(r.GetName(), roomFacts(r.GetId())) }},
				disbandAction(env, r),
			}
		},
	})
})

// hostName returns the name of the icebath that hosts a room.
func hostName(r *roomsv1.Room) string {
	switch {
	case r.GetHere():
		return kit.T("Here")
	case r.GetReplica():
		return kit.Or(r.GetHome(), r.GetAuthority())
	}
	return r.GetAuthority()
}

// stopAction stops every reply in a room.
func stopAction(env *kit.Env, r *roomsv1.Room) kit.Action {
	return kit.Action{Label: kit.T("Stop the replies"), Key: "x", Tone: style.Warning, Disabled: !live(r), Run: func(ctx context.Context) error {
		answer, err := service(env).Stop(ctx, &roomsv1.StopRequest{Room: r.GetId(), Id: uuid.NewString()})
		if err != nil {
			return err
		}
		done := kit.T("Nothing was running")
		if n := answer.GetStopped(); n > 0 {
			done = kit.N(n, "%d reply was stopped", "%d replies were stopped", n)
		}
		told(env, r, done)
		return nil
	}}
}

// renameAction renames a room.
func renameAction(env *kit.Env, r *roomsv1.Room) kit.Action {
	return kit.Action{Label: kit.T("Rename"), Key: "n", Disabled: !live(r), Do: func() {
		id := uuid.NewString()
		env.Prompt(kit.Prompt{
			Title: kit.T("Rename %s", r.GetName()), Label: kit.T("Name"), Value: r.GetName(), Yes: kit.T("Rename"),
			Submit: func(ctx context.Context, name string) error {
				_, err := service(env).Rename(ctx, &roomsv1.RenameRequest{Room: r.GetId(), Name: name, Id: id})
				if err != nil {
					id = uuid.NewString()
					return err
				}
				told(env, r, kit.T("The room is renamed"))
				return nil
			},
		})
	}}
}

// disbandAction ends a room permanently.
func disbandAction(env *kit.Env, r *roomsv1.Room) kit.Action {
	return kit.Action{
		Label: kit.T("Disband"), Key: "d", Tone: style.Danger, Disabled: !live(r),
		Confirm: kit.T("Disband %s for good? Its replies stop, and nobody can write in it again. You can read its log for a while longer.", r.GetName()),
		Run: func(ctx context.Context) error {
			_, err := service(env).Disband(ctx, &roomsv1.DisbandRequest{Room: r.GetId()})
			if err == nil {
				told(env, r, kit.T("%s is disbanded", r.GetName()))
			}
			return err
		},
	}
}

// roomFacts shows the server's complete current state for a room.
var roomFacts = component.New(func(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	read := kit.UseQuery(c, func(ctx context.Context) (*roomsv1.StateResponse, error) {
		return service(env).State(ctx, &roomsv1.StateRequest{Room: id, Disbanded: true})
	}, id)
	return kit.Body(kit.BodyProps{
		About:   kit.T("This is everything the server knows about the room right now."),
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: read.Reload}},
	}, kit.Load(read, func(r *roomsv1.StateResponse) element.Node { return scroll(kit.DetailOf(r)) }))
})

// pagedProps are the props of paged.
type pagedProps struct {
	nth  int        // First page to show, counted from 1
	all  bool       // Includes disbanded rooms
	back kit.Action // Returns to the room list. It is set when the page replaces the list instead of opening on top of it.
}

// paged lists the rooms one page at a time, for servers with a large number of rooms.
var paged = component.New(func(c *state.Ctx, props pagedProps) element.Node {
	env := kit.Use(c)
	nth, turn := state.UseState(c, max(props.nth, 1))
	read := kit.UseQuery(c, func(ctx context.Context) (*roomsv1.ListResponse, error) {
		const size = 50
		return service(env).List(ctx, &roomsv1.ListRequest{Disbanded: props.all, Limit: size, Offset: int32(size * (nth - 1))})
	}, nth, props.all)
	back := props.back
	back.Hidden = back.Do == nil
	return kit.Body(kit.BodyProps{
		About: kit.T("Page %d. The most recently changed rooms come first.", nth),
		Actions: []kit.Action{
			back,
			{Label: kit.T("Previous page"), Key: "[", Disabled: nth == 1, Do: func() { turn(nth - 1) }},
			{Label: kit.T("Next page"), Key: "]", Disabled: !read.Value.GetMore(), Do: func() { turn(nth + 1) }},
			{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
		},
	}, kit.Load(read, func(r *roomsv1.ListResponse) element.Node {
		if len(r.GetRooms()) == 0 && nth > 1 {
			return kit.Empty(kit.T("There are no rooms on this page."))
		}
		return roomTable(r.GetRooms())
	}))
})

// peersTab lists the other icebaths that can share rooms and provide members.
var peersTab = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	read := kit.UseQuery(c, func(ctx context.Context) (*roomsv1.PeersResponse, error) {
		return service(env).Peers(ctx, &roomsv1.PeersRequest{})
	})
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("A room can have members from other icebaths, and other icebaths can keep a copy of the room for their users."),
		Actions: []kit.Action{
			{Label: kit.T("Set up peers"), Key: "p", Do: func() { env.Open("peers", "") }},
			{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
		},
	}, kit.Load(read, func(r *roomsv1.PeersResponse) element.Node {
		return column(
			kit.Facts(kit.Fact{Label: kit.T("Address for peers"), Value: kit.Or(r.GetReachedAt(), kit.T("No address is set."))}),
			kit.Table(kit.TableProps[*roomsv1.Peer]{
				Label: kit.T("Peers"), Items: r.GetPeers(), Key: (*roomsv1.Peer).GetName,
				Empty: kit.T("This profile has no peers. Set one up to share rooms with it."),
				Columns: []kit.Column[*roomsv1.Peer]{
					{Title: kit.T("Name"), Width: 16, Text: (*roomsv1.Peer).GetName},
					{Title: kit.T("Address"), Width: style.Fr(2), Text: (*roomsv1.Peer).GetUrl},
					{Title: kit.T("Profile"), Width: 14, Text: func(p *roomsv1.Peer) string { return kit.Or(p.GetProfile(), kit.T("Default")) }},
					{Title: kit.T("Key"), Width: 9, Text: keyWords, Tone: keyTone},
					{Title: kit.T("Note"), Width: style.Fr(1), Quiet: true, Text: (*roomsv1.Peer).GetNote},
				},
			}))
	}))
})

// keyWords reports whether an API key is saved for a peer. Sharing a room and adding a member both need the key.
func keyWords(p *roomsv1.Peer) string {
	if p.GetKeyed() {
		return kit.T("Saved")
	}
	return kit.T("Missing")
}

// keyTone returns the tone for keyWords.
func keyTone(p *roomsv1.Peer) style.Tone {
	if p.GetKeyed() {
		return style.Success
	}
	return style.Danger
}

// useLimits fetches the limits for rooms.
func useLimits(c *state.Ctx) kit.Query[*roomsv1.CapabilitiesResponse] {
	env := kit.Use(c)
	return kit.UseQuery(c, func(ctx context.Context) (*roomsv1.CapabilitiesResponse, error) {
		return service(env).Capabilities(ctx, &roomsv1.CapabilitiesRequest{})
	})
}

// limitsTab shows the limits for rooms and who can be a member.
var limitsTab = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	read := useLimits(c)
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("The limits for rooms on this icebath, and who can be a member."),
		Actions: []kit.Action{
			{Label: kit.T("Room settings"), Key: "e", Do: func() { env.Open(kit.SettingsView, "rooms") }},
			{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
		},
	}, kit.Load(read, func(r *roomsv1.CapabilitiesResponse) element.Node {
		return scroll(kit.Facts(limitFacts(r)...),
			kit.Section(kit.T("Discussions"), kit.Facts(
				kit.Fact{Label: kit.T("Rounds before a pause"), Value: kit.Number(r.GetMaxRounds())},
				kit.Fact{Label: kit.T("Replies before a pause"), Value: kit.Number(r.GetMaxMessages())},
				kit.Fact{Label: kit.T("Continuations"), Value: kit.Number(r.GetMaxContinues())},
			)),
			kit.Section(kit.T("Files and text"), kit.Facts(
				kit.Fact{Label: kit.T("One file"), Value: kit.Size(float64(r.GetFileBytes()))},
				kit.Fact{Label: kit.T("One message"), Value: held(r.GetMessageFiles(), r.GetMessageBytes())},
				kit.Fact{Label: kit.T("Waiting for a message"), Value: held(r.GetPendingFiles(), r.GetPendingBytes())},
				kit.Fact{Label: kit.T("Kept for"), Value: seconds(r.GetUploadSeconds())},
				kit.Fact{Label: kit.T("Whole room"), Value: held(r.GetRoomFiles(), r.GetRoomBytes())},
				kit.Fact{Label: kit.T("File name"), Value: characters(r.GetFileNameChars())},
				kit.Fact{Label: kit.T("Message text"), Value: kit.Size(float64(r.GetTextBytes()))},
				kit.Fact{Label: kit.T("Loaded at a time"), Value: kit.N(r.GetPageLimit(), "%d event", "%d events", r.GetPageLimit())},
			)))
	}))
})

// held describes a limit on the number of files and their total size.
func held(files int32, bytes int64) string {
	return kit.N(files, "%d file, %s", "%d files, %s together", files, kit.Size(float64(bytes)))
}

// characters returns a number of characters in words.
func characters(n int32) string {
	return kit.N(n, "%d character", "%d characters", n)
}

// limitFacts describes who can be a member and which names and handles are allowed.
func limitFacts(r *roomsv1.CapabilitiesResponse) []kit.Fact {
	driver, tone := kit.T("This icebath runs the replies in its rooms."), style.Success
	if !r.GetDriver() {
		driver, tone = kit.T("This icebath is not running replies right now, so members stay silent."), style.Warning
	}
	remote := kit.T("Rooms here can have members from peers.")
	if !r.GetPeers() {
		remote = kit.T("Rooms here cannot have members from peers.")
	}
	routing := make([]string, len(r.GetRouting()))
	for i, mode := range r.GetRouting() {
		routing[i] = routingWords(mode)
	}
	facts := []kit.Fact{
		{Label: kit.T("Replies"), Value: driver, Tone: tone},
		{Label: kit.T("Members"), Value: kit.T("%d to %d in a room", r.GetLeastMembers(), r.GetMostMembers())},
		{Label: kit.T("Available profiles"), Value: list(r.GetProfiles())},
		{Label: kit.T("Peers"), Value: remote},
		{Label: kit.T("Who can answer"), Value: strings.Join(routing, "\n")},
		{Label: kit.T("Names"), Value: characters(r.GetNameChars())},
		{Label: kit.T("Handles"), Value: kit.T("%s: a letter or a digit, then letters, digits, dots, underscores, colons and dashes",
			characters(r.GetHandleChars())), Hint: r.GetHandlePattern()},
		{Label: kit.T("Reserved handles"), Value: list(r.GetReservedHandles())},
		{Label: kit.T("This icebath"), Value: r.GetAuthority()},
	}
	link := r.GetLink()
	if link.GetEnabled() {
		security := kit.T("encrypted")
		if link.GetSecurity() == "loopback" {
			security = kit.T("on this computer only")
		}
		return append(facts, kit.Fact{Label: kit.T("Rooms elsewhere"), Tone: style.Success,
			Value: kit.T("Other icebaths can add %s as a member at %s, %s.", link.GetProfile(), link.GetUrl(), security)})
	}
	return append(facts,
		kit.Fact{Label: kit.T("Rooms elsewhere"), Value: link.GetReasonWords(), Tone: style.Warning},
		kit.Fact{Label: kit.T("How to fix it"), Value: link.GetAdvice()})
}
