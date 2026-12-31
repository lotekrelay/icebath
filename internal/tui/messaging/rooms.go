package messaging

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// useRooms is a hook that follows every room, the disbanded ones too when old is set.
func useRooms(c *state.Ctx, old bool) link.Data[[]*roomsv1.Room] {
	return link.LiveOf(c, func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *icebath.RoomsFollower {
		return w.FollowRooms(ctx, &roomsv1.WatchRequest{Disbanded: old}, func(*roomsv1.WatchResponse) { changed() }, opts)
	}, (*icebath.RoomsFollower).Rooms, old)
}

// useLimits is a hook that reads what rooms can hold, and who can sit in them.
func useLimits(c *state.Ctx) link.Data[*roomsv1.CapabilitiesResponse] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) (*roomsv1.CapabilitiesResponse, error) {
		return roomsv1connect.NewRoomsServiceClient(conn).Capabilities(ctx, &roomsv1.CapabilitiesRequest{})
	})
}

// waitingRooms counts what waits for the person in rooms.
func waitingRooms(c *state.Ctx) shell.Count {
	all, _ := useRooms(c, false).Value()
	n := 0
	for _, r := range all {
		n += int(r.GetStatus().GetWaiting())
	}
	return shell.Count{N: n, Urgent: n > 0}
}

// roomsPage is the page of the rooms: those where several agents answer the person together, and the chats of the chat apps.
var roomsPage = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "rooms")
	shell.UseVisit(c, v, func(v shell.Visit) {
		switch verb, _, _ := strings.Cut(v.Argument, " "); {
		case settingsform.Asked(v):
			show(settingsform.ID)
		case verb == "chats":
			show("chats")
		default:
			show("rooms")
		}
	})
	return ui.Parts("Rooms", state.Bind(at, show), ui.Part{ID: "rooms", Label: "Rooms", Content: roomList(v)},
		ui.Part{ID: "chats", Label: "Chats in apps", Content: appChats(v)}, settingsform.Part("rooms", v))
})

// standing is how a room does, as a mark and a word.
func standing(r *roomsv1.Room) (ui.State, string) {
	s := r.GetStatus()
	switch {
	case r.GetDisbanded() != nil:
		return ui.Off, "disbanded"
	case s.GetWaiting() > 0:
		return ui.Attention, plural(int(s.GetWaiting()), "thing waits for you", "things wait for you")
	case s.GetStalled() || s.GetError() != "":
		return ui.Failed, "stuck"
	case s.GetBlocked():
		return ui.Attention, "held up"
	case s.GetWorking():
		return ui.Working, "replying"
	case r.GetReplica():
		return ui.Good, "quiet, a copy"
	}
	return ui.Good, "quiet"
}

func handles(members []*roomsv1.Member) []string {
	all := make([]string, len(members))
	for i, m := range members {
		all[i] = "@" + flat(m.GetHandle())
	}
	return all
}

var roomList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	here, words := state.Use(c, ui.Here), link.Words(c)
	old, showOld := state.UseState(c, false)
	making, create := state.UseState(c, false)
	naming, rename := state.UseState[*roomsv1.Room](c, nil)
	all, limits := useRooms(c, old), useLimits(c)
	stop, disband := useStop(c), useDisband(c)
	_, has := all.Value()
	enterRoom := func(id, name string) { enter(here, "room", id, flat(name)) }
	useWanted(c, wanted{v, has, func(argument string) {
		verb, _, _ := strings.Cut(argument, " ")
		if settingsform.Asked(v) || verb == "chats" {
			return
		}
		rooms, _ := all.Value()
		for _, r := range rooms {
			if r.GetId() == argument || strings.EqualFold(r.GetName(), argument) {
				enterRoom(r.GetId(), r.GetName())
			}
		}
	}})
	add := ui.Can("New room", "n", func() { create(true) })
	add.Disabled = limits.Phase() != link.Ready
	look := ui.Can("Show disbanded rooms", "e", func() { showOld(!old) })
	if old {
		look.Label = "Hide disbanded rooms"
	}
	can, _ := limits.Value()
	var note element.Node
	switch {
	case limits.Err() != nil:
		note = ui.Status(ui.Attention, "What rooms can hold could not be read. "+link.Sentence(limits.Err()))
	case can != nil && !can.GetDriver():
		note = ui.Status(ui.Attention, "This icebath does not run the replies of its rooms right now, so nobody answers in them.")
	}
	list := component.Col(ui.Filling(component.Props{Gap: 1}), ui.Buttons(false, add, look), note, ui.Show(all, func(rooms []*roomsv1.Room) element.Node {
		return ui.Browse(ui.Browser[*roomsv1.Room]{Label: "Rooms", Items: rooms, Key: (*roomsv1.Room).GetId, Page: []ui.Command{add, look},
			Row: func(r *roomsv1.Room) ui.Row {
				mark, word := standing(r)
				return ui.Row{State: mark, Name: flat(r.GetName()), About: strings.Join(handles(r.GetMembers()), " "), Status: word}
			},
			Commands: func(r *roomsv1.Room) []ui.Command {
				all := []ui.Command{ui.Can("Open the room", "o", func() { enterRoom(r.GetId(), r.GetName()) })}
				if r.GetDisbanded() != nil {
					return all
				}
				if r.GetStatus().GetWorking() {
					all = append(all, ui.Do("Stop the replies", "s", stop, r.GetId()))
				}
				return append(all, ui.Can("Rename", "r", func() { rename(r) }), ui.Do("Disband", "x", disband, r))
			},
			Detail: func(r *roomsv1.Room) element.Node {
				hosted := "Here"
				if r.GetReplica() {
					hosted = cmp.Or(clean(r.GetHome()), "Another icebath")
				}
				var shared []string
				for _, s := range r.GetShares() {
					shared = append(shared, s.GetPeer())
				}
				return column(seats(r, nil), facts(ui.Fact{Label: "Hosted", Value: hosted}, ui.Fact{Label: "Shared with", Value: words.List(shared...)}, ui.Fact{Label: "Last change", Value: ago(words, r.GetUpdated())},
					ui.Fact{Label: "Error", Value: clean(r.GetStatus().GetError()), State: ui.Failed}, ui.Fact{Label: "Disbanded", Value: when(words, r.GetDisbanded())}))
			},
			Empty: nothing("No room yet", "In a room several agents answer you together, and read each other.", add)})
	}))
	var open, dialog element.Node
	if verb, id := entered(here); verb == "room" {
		open = room(roomProps{id: id, limits: can})
	}
	switch {
	case making && can != nil:
		dialog = box("New room", func() { create(false) }, newRoom(newRoomProps{can, func() { create(false) }, func(id, name string) { create(false); enterRoom(id, name) }}))
	case naming != nil:
		dialog = box("Rename "+flat(naming.GetName()), func() { rename(nil) }, renameRoom(renameProps{room: naming, shut: func() { rename(nil) }}))
	}
	return element.Fragment(layers(list, open), dialog)
})

func useStop(c *state.Ctx) link.Doing[string, struct{}] {
	return link.Do(c, link.Act[string]{Name: "Stop the replies", Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		done, err := roomsv1connect.NewRoomsServiceClient(conn).Stop(ctx, &roomsv1.StopRequest{Room: id})
		if done.GetStopped() == 0 {
			return link.Outcome{Tone: link.Note, Said: "Nobody was replying."}, err
		}
		return link.Did(plural(int(done.GetStopped()), "reply is stopped.", "replies are stopped.")), err
	}})
}

func useDisband(c *state.Ctx) link.Doing[*roomsv1.Room, struct{}] {
	return link.Do(c, link.Act[*roomsv1.Room]{Name: "Disband the room", Ask: func(r *roomsv1.Room) *link.Question {
		return &link.Question{Title: "Disband " + flat(r.GetName()) + "?", Text: "Its work stops, the sessions of its members end, and nobody can write in it again. What was said stays readable for a while.", Yes: "Disband", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, r *roomsv1.Room) (link.Outcome, error) {
		done, err := roomsv1connect.NewRoomsServiceClient(conn).Disband(ctx, &roomsv1.DisbandRequest{Room: r.GetId()})
		said := flat(r.GetName()) + " is disbanded."
		if done.GetStopped() > 0 {
			said += " " + plural(int(done.GetStopped()), "reply was stopped.", "replies were stopped.")
		}
		return link.Did(said), err
	}})
}

// later says that a change to a copied room waits for its host, whose events come with a sequence number of 0.
func later(event *roomsv1.Event, said string) link.Outcome {
	if event != nil && event.GetSeq() == 0 {
		return link.Outcome{Tone: link.Note, Said: "The host of the room gets this as soon as it is reached."}
	}
	return link.Did(said)
}

type renameProps struct {
	room *roomsv1.Room
	shut func()
	done func(name string) // Runs with the new name in place of shut. Nil only closes the dialog.
}

var renameRoom = component.New(func(c *state.Ctx, p renameProps) element.Node {
	save := link.Do(c, link.Act[string]{Name: "Rename the room", Inline: true, Done: func(name string, _ link.Outcome) {
		p.shut()
		if p.done != nil {
			p.done(strings.TrimSpace(name))
		}
	}, Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		done, err := roomsv1connect.NewRoomsServiceClient(conn).Rename(ctx, &roomsv1.RenameRequest{Room: p.room.GetId(), Name: strings.TrimSpace(name)})
		return later(done.GetEvent(), ""), err
	}})
	return component.Form(component.FormProps[string]{Field: component.Field[string]{Value: state.Default(p.room.GetName())}, Action: save.Submit, Render: func(name state.Binding[string]) element.Node {
		input := field("Name", "", name)
		input.Required = true
		return column(arriving(input), sends(sendsProps{yes: "Rename", busy: save.Pending(), shut: p.shut}))
	}})
})

type newRoomProps struct {
	limits *roomsv1.CapabilitiesResponse
	shut   func()
	made   func(id, name string)
}

// making is a room that is not there yet. A member on another icebath is written "<peer>/<profile there>".
type making struct {
	name  string
	local []string
	away  []string
}

var newRoom = component.New(func(c *state.Ctx, p newRoomProps) element.Node {
	peers := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*roomsv1.Peer, error) {
		if !p.limits.GetPeers() {
			return nil, nil
		}
		all, err := roomsv1connect.NewRoomsServiceClient(conn).Peers(ctx, &roomsv1.PeersRequest{})
		return all.GetPeers(), err
	}, p.limits.GetPeers())
	least, most := int(p.limits.GetLeastMembers()), int(p.limits.GetMostMembers())
	create := link.Do(c, link.Act[*making]{Name: "Make the room", Inline: true, Call: func(ctx context.Context, conn link.Conn, m *making) (link.Outcome, error) {
		request := &roomsv1.CreateRequest{Name: strings.TrimSpace(m.name)}
		for _, name := range m.local {
			request.Members = append(request.Members, &roomsv1.Member{Profile: name})
		}
		for _, at := range m.away {
			peer, profile, _ := strings.Cut(at, "/")
			request.Members = append(request.Members, &roomsv1.Member{Peer: peer, PeerProfile: profile, Handle: cmp.Or(profile, peer)})
		}
		done, err := roomsv1connect.NewRoomsServiceClient(conn).Create(ctx, request)
		if err == nil {
			p.made(done.GetRoom().GetId(), done.GetRoom().GetName())
		}
		return link.Outcome{}, err
	}})
	options := func(all []string) component.Choices[string] {
		choices := component.Choices[string]{}
		for _, name := range all {
			choices.Options = append(choices.Options, component.Choice[string]{Item: component.Item{Label: name}, Value: name})
		}
		return choices
	}
	var away []string
	others, _ := peers.Value()
	for _, at := range others {
		if at.GetKeyed() {
			away = append(away, strings.TrimSuffix(at.GetName()+"/"+at.GetProfile(), "/"))
		}
	}
	first := making{local: slices.Clone(p.limits.GetProfiles()[:min(least, len(p.limits.GetProfiles()))])}
	return component.Form(component.FormProps[making]{Field: component.Field[making]{Value: state.Default(first)}, Action: func(ctx context.Context, m making) error {
		switch n := len(m.local) + len(m.away); {
		case n < least:
			return errors.New("A room needs at least " + plural(least, "member.", "members."))
		case most > 0 && n > most:
			return errors.New("A room has at most " + plural(most, "member.", "members."))
		}
		return create.Submit(ctx, &m)
	}, Render: func(m state.Binding[making]) element.Node {
		name := field("Name", "", m.Field(func(m *making) *string { return &m.name }))
		name.Required, name.MaxLength = true, int(p.limits.GetNameChars())
		var remote, few, trouble element.Node
		if len(away) > 0 {
			remote = component.MultiSelect(component.MultiSelectProps[string]{Choices: options(away), Field: component.Field[[]string]{Props: component.Props{Label: "Members on other icebaths", MaxHeight: 6}, Value: m.Field(func(m *making) *[]string { return &m.away })}})
		}
		if peers.Err() != nil {
			trouble = ui.Status(ui.Attention, "The other icebaths could not be read. "+link.Sentence(peers.Err()))
		}
		if len(p.limits.GetProfiles())+len(away) < least {
			few = ui.Status(ui.Attention, "Every member is a profile, and this icebath has too few. Make another one under Settings, Profiles.")
		}
		return column(arriving(name), component.MultiSelect(component.MultiSelectProps[string]{Choices: options(p.limits.GetProfiles()), Field: component.Field[[]string]{Props: component.Props{Label: "Who answers in it", MaxHeight: 8},
			Hint: "From " + plural(least, "member", "members") + " to " + plural(most, "member", "members") + ".", Value: m.Field(func(m *making) *[]string { return &m.local })}}), remote, trouble, few,
			went(create), sends(sendsProps{yes: "Make it", busy: create.Pending(), shut: p.shut}))
	}})
})

// seats shows who is in a room and what each does now. Without tasks it says only who is reached.
func seats(r *roomsv1.Room, tasks []*roomsv1.Task) element.Node {
	rows := make([]element.Node, len(r.GetMembers()))
	for i, m := range r.GetMembers() {
		mark, word := doing(m, tasks)
		name := "@" + flat(m.GetHandle())
		if m.GetPeer() != "" {
			name += " on " + m.GetPeer()
		}
		rows[i] = ui.Status(mark, strings.Join(some(name, word), " "))
	}
	return component.Row(component.Props{ColumnGap: 3, FlexWrap: on, FlexShrink: off, MinWidth: 0}, rows...)
}

func doing(m *roomsv1.Member, tasks []*roomsv1.Task) (ui.State, string) {
	switch m.GetLink() {
	case "unavailable":
		return ui.Failed, "is not reached"
	case "reauthorize":
		return ui.Attention, "needs a new seat"
	}
	var task *roomsv1.Task
	for _, t := range tasks {
		if t.GetMember() == m.GetId() && (task == nil || t.GetStatus() == "running") {
			task = t
		}
	}
	switch task.GetStatus() {
	case "":
		return ui.Good, ""
	case "running":
		if task.GetTool() != "" {
			return ui.Working, "uses " + flat(task.GetTool())
		}
		return ui.Working, "replies"
	case "queued":
		return ui.Plain, "comes next"
	case "stopping":
		return ui.Working, "stops"
	case "deferred":
		return ui.Attention, "replies later"
	case "indeterminate":
		return ui.Attention, "may have replied"
	}
	return ui.Plain, task.GetStatus()
}
