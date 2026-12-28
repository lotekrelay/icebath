package rooms

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// membersProps are the props of membersTab.
type membersProps struct {
	room    *roomsv1.Room
	mention func(handle string) // Mentions a member in the unsent message
}

// membersTab lists a room's members.
var membersTab = component.New(func(c *state.Ctx, props membersProps) element.Node {
	env := kit.Use(c)
	r := props.room
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("Write @ and a member's handle to mention it. If a message does not mention anyone, the room's settings decide who answers."),
		Actions: []kit.Action{{Label: kit.T("Edit the members"), Key: "e", Primary: true, Disabled: !live(r), Do: func() {
			env.Push(kit.T("Members of %s", r.GetName()), editMembers(r))
		}}},
	}, focused(kit.Table(kit.TableProps[*roomsv1.Member]{
		Label: kit.T("Members"), Items: r.GetMembers(), Key: (*roomsv1.Member).GetId, NoSort: true,
		Columns: []kit.Column[*roomsv1.Member]{
			{Title: kit.T("Name"), Width: style.Fr(2), Text: memberName},
			{Title: kit.T("Handle"), Width: style.Fr(2), Text: func(m *roomsv1.Member) string { return "@" + m.GetHandle() }},
			{Title: kit.T("Profile"), Width: style.Fr(2), Text: memberHome},
			{Title: kit.T("Icebath"), Width: 17, Text: func(m *roomsv1.Member) string { said, _ := linkWords(m); return said },
				Tone: func(m *roomsv1.Member) style.Tone { _, tone := linkWords(m); return tone }},
			{Title: kit.T("Problem"), Width: style.Fr(2), Quiet: true, Text: (*roomsv1.Member).GetLinkError},
		},
		OnOpen: func(m *roomsv1.Member) {
			said, tone := linkWords(m)
			env.Show(memberName(m), kit.Facts(
				kit.Fact{Label: kit.T("Handle"), Value: "@" + m.GetHandle()},
				kit.Fact{Label: kit.T("Profile"), Value: memberHome(m)},
				kit.Fact{Label: kit.T("Icebath"), Value: said, Tone: tone},
				kit.Fact{Label: kit.T("Problem"), Value: m.GetLinkError(), Tone: style.Danger},
				kit.Fact{Label: kit.T("Installation"), Value: m.GetInstallation()},
				kit.Fact{Label: kit.T("ID"), Value: m.GetId()},
			))
		},
		Actions: func(m *roomsv1.Member) []kit.Action {
			return []kit.Action{{Label: kit.T("Mention"), Key: "w", Disabled: !live(r), Do: func() { props.mention(m.GetHandle()) }}}
		},
	})))
})

// seat is a member that is being edited. Its key stays the same while everything else changes.
type seat struct {
	key    string
	member *roomsv1.Member
	kept   bool // Reports that the member is already in the room
}

// newSeat returns a seat for a new member.
func newSeat(m *roomsv1.Member) seat {
	return seat{key: uuid.NewString(), member: m}
}

// membersOf returns the members in the seats.
func membersOf(seats []seat) []*roomsv1.Member {
	out := make([]*roomsv1.Member, len(seats))
	for i, s := range seats {
		out[i] = s.member
	}
	return out
}

// addProfile asks for a profile on this icebath and adds it as a member.
func addProfile(env *kit.Env, profiles []string, seats state.Binding[[]seat]) {
	options := make([]kit.Choice, 0, len(profiles))
	for _, p := range profiles {
		about := ""
		if slices.ContainsFunc(seats.Get(), func(s seat) bool { return s.member.GetPeer() == "" && s.member.GetProfile() == p }) {
			about = kit.T("Already a member")
		}
		options = append(options, kit.Choice{Value: p, About: about})
	}
	env.Choose(kit.Choosing{Title: kit.T("Profile to add"), Options: options, Pick: func(_ context.Context, profile string) error {
		seats.Update(func(all []seat) []seat { return append(slices.Clone(all), newSeat(&roomsv1.Member{Profile: profile})) })
		return nil
	}})
}

// addRemote asks for a peer's profile and adds it as a member.
func addRemote(env *kit.Env, peers []*roomsv1.Peer, seats state.Binding[[]seat]) {
	options := make([]kit.Choice, len(peers))
	for i, p := range peers {
		options[i] = kit.Choice{Value: p.GetName(), About: p.GetUrl(), Disabled: !p.GetKeyed()}
		if !p.GetKeyed() {
			options[i].About = kit.T("No API key")
		}
	}
	env.Ask(kit.T("Member from a peer"), kit.FormProps{
		Message: &roomsv1.Member{}, Only: []string{"peer", "peer_profile", "handle", "name"}, Yes: kit.T("Add"),
		Labels: map[string]string{
			"peer": kit.T("Peer"), "peer_profile": kit.T("Profile there"), "handle": kit.T("Handle"), "name": kit.T("Name"),
		},
		Hints: map[string]string{
			"peer":         kit.T("The icebath where the member runs."),
			"peer_profile": kit.T("If you leave it empty, the peer's default profile is used."),
			"handle":       kit.T("The word after the @ in a mention. If you leave it empty, the profile's name is used."),
			"name":         kit.T("The member's name in the room. If you leave it empty, the handle is used."),
		},
		Choices: map[string][]kit.Choice{"peer": options},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			seats.Update(func(all []seat) []seat { return append(slices.Clone(all), newSeat(m.(*roomsv1.Member))) })
			return nil
		},
	})
}

// editSeat asks for a member's handle and name.
func editSeat(env *kit.Env, s seat, seats state.Binding[[]seat]) {
	fields := []string{"handle", "name"}
	if !s.kept {
		fields = append(fields, "id")
	}
	env.Ask(kit.T("Edit %s", seatName(s)), kit.FormProps{
		Message: s.member, Only: fields, Yes: kit.T("Use"),
		Labels: map[string]string{"handle": kit.T("Handle"), "name": kit.T("Name"), "id": kit.T("Member ID")},
		Hints: map[string]string{
			"handle": kit.T("The word after the @ in a mention. If you leave it empty, the profile's name is used."),
			"name":   kit.T("The member's name in the room. If you leave it empty, the handle is used."),
			"id":     kit.T("The member's permanent ID. If you leave it empty, the handle is used."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			seats.Update(func(all []seat) []seat {
				all = slices.Clone(all)
				for i := range all {
					if all[i].key == s.key {
						all[i].member = m.(*roomsv1.Member)
					}
				}
				return all
			})
			return nil
		},
	})
}

// seatName returns a member's display name, even before the server has assigned a handle.
func seatName(s seat) string {
	return kit.Or(memberName(s.member), s.member.GetProfile(), s.member.GetPeerProfile(), s.member.GetPeer())
}

// seatTable lists a room's seats with the actions for the selected seat.
func seatTable(env *kit.Env, seats state.Binding[[]seat]) element.Node {
	move := func(key string, by int) func() {
		return func() {
			seats.Update(func(all []seat) []seat {
				all = slices.Clone(all)
				at := slices.IndexFunc(all, func(s seat) bool { return s.key == key })
				if to := at + by; at >= 0 && to >= 0 && to < len(all) {
					all[at], all[to] = all[to], all[at]
				}
				return all
			})
		}
	}
	return kit.Table(kit.TableProps[seat]{
		Label: kit.T("Members"), Items: seats.Get(), Key: func(s seat) string { return s.key }, NoSort: true,
		Empty: kit.T("There are no members yet. Add profiles from this icebath or members from peers."),
		Columns: []kit.Column[seat]{
			{Title: kit.T("Name"), Width: style.Fr(2), Text: seatName},
			{Title: kit.T("Handle"), Width: style.Fr(2), Text: func(s seat) string {
				if s.member.GetHandle() == "" {
					return kit.T("Profile's name")
				}
				return "@" + s.member.GetHandle()
			}},
			{Title: kit.T("Profile"), Width: style.Fr(2), Text: func(s seat) string { return memberHome(s.member) }},
		},
		OnOpen: func(s seat) { editSeat(env, s, seats) },
		Actions: func(s seat) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Edit handle and name"), Key: "e", Do: func() { editSeat(env, s, seats) }},
				{Label: kit.T("Move up"), Key: "[", Do: move(s.key, -1)},
				{Label: kit.T("Move down"), Key: "]", Do: move(s.key, 1)},
				{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Do: func() {
					seats.Update(func(all []seat) []seat {
						return slices.DeleteFunc(slices.Clone(all), func(o seat) bool { return o.key == s.key })
					})
				}},
			}
		},
	})
}

// saving is the state of a page that saves its changes: whether a save is running, and the error from the last save.
type saving struct {
	busy   bool
	failed string
	run    func(work func(ctx context.Context) error, done func())
}

// useSaving returns the saving state for a page. Its run function calls done after the work succeeds.
func useSaving(c *state.Ctx) saving {
	env := kit.Use(c)
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	return saving{busy: busy, failed: failed, run: func(work func(ctx context.Context) error, done func()) {
		if busy {
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			err := work(env.Life())
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			done()
		}()
	}}
}

// status shows the error, or a spinner while the work is running.
func (s saving) status() element.Node {
	switch {
	case s.busy:
		return component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Saving")}})
	case s.failed != "":
		return kit.Banner(style.Danger, s.failed)
	}
	return nil
}

// newRoomProps are the props of newRoom.
type newRoomProps struct {
	start  string          // Initial name and members, in the command's syntax
	done   func(id string) // Called with the new room's ID
	cancel func()          // Called when the user cancels
}

// startSeats reads a room's name and members from the command's arguments. A member from a peer is written as peer/profile.
func startSeats(start string) (name string, seats []seat) {
	said := words(start)
	if len(said) == 0 {
		return "", nil
	}
	for _, word := range said[1:] {
		if peer, profile, remote := strings.Cut(word, "/"); remote {
			seats = append(seats, newSeat(&roomsv1.Member{Peer: peer, PeerProfile: profile}))
		} else {
			seats = append(seats, newSeat(&roomsv1.Member{Profile: word}))
		}
	}
	return said[0], seats
}

// newRoom is the page for creating a room.
var newRoom = component.New(func(c *state.Ctx, props newRoomProps) element.Node {
	env := kit.Use(c)
	limits := useLimits(c)
	peers := kit.UseQuery(c, func(ctx context.Context) (*roomsv1.PeersResponse, error) {
		return service(env).Peers(ctx, &roomsv1.PeersRequest{})
	})
	startName, startMembers := startSeats(props.start)
	name := state.UseBinding(c, state.Default(startName))
	id := state.UseBinding(c, state.Default(""))
	seats := state.UseBinding(c, state.Default(startMembers))
	save := useSaving(c)
	most, least := int(limits.Value.GetMostMembers()), int(limits.Value.GetLeastMembers())
	full := most > 0 && len(seats.Get()) >= most

	create := func() {
		save.run(func(ctx context.Context) error {
			answer, err := service(env).Create(ctx, &roomsv1.CreateRequest{
				Id: strings.TrimSpace(id.Get()), Name: name.Get(), Members: membersOf(seats.Get()),
			})
			if err != nil {
				return err
			}
			if answer.GetExisted() {
				env.Notify(style.Warning, kit.T("This room already exists"), answer.GetRoom().GetName())
			}
			props.done(answer.GetRoom().GetId())
			return nil
		}, func() {})
	}
	about := kit.T("The members answer one after another.")
	if most > 0 {
		about += " " + kit.T("A room has %d to %d members.", least, most)
	}
	return kit.Body(kit.BodyProps{
		About: about, Group: kit.T("New room"),
		Actions: []kit.Action{
			{Label: kit.T("Create the room"), Key: "ctrl+s", Global: true, Primary: true, Disabled: save.busy, Do: create},
			{Label: kit.T("Add a profile"), Key: "a", Disabled: full, Do: func() { addProfile(env, limits.Value.GetProfiles(), seats) }},
			{Label: kit.T("Add from a peer"), Key: "p", Disabled: full || len(peers.Value.GetPeers()) == 0,
				Do: func() { addRemote(env, peers.Value.GetPeers(), seats) }},
			{Label: kit.T("Cancel"), Do: props.cancel},
		},
	},
		save.status(),
		component.Row(component.Props{Gap: 2, FlexShrink: style.Off},
			component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Name"), AutoFocus: true, Style: kit.Fill}, Value: name,
			}, MaxLength: int(limits.Value.GetNameChars())}}),
			component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
				Props: component.Props{Label: kit.T("ID"), Style: kit.Fill}, Value: id,
			}, Placeholder: kit.T("Chosen automatically if empty")}}),
		),
		seatTable(env, seats))
})

// editMembers is the page for changing a room's members. It starts with the members the room has when the page opens.
var editMembers = component.New(func(c *state.Ctx, r *roomsv1.Room) element.Node {
	env := kit.Use(c)
	limits := useLimits(c)
	seats := state.UseBinding(c, state.Default(seatsOf(r)))
	id := state.UseRef(c, uuid.NewString())
	save := useSaving(c)
	apply := func() {
		save.run(func(ctx context.Context) error {
			_, err := service(env).EditMembers(ctx, &roomsv1.EditMembersRequest{
				Room: r.GetId(), Id: id.Current, Revision: r.GetRevision(), Members: membersOf(seats.Get()),
			})
			// The next save is a separate change, so it needs its own ID.
			id.Current = uuid.NewString()
			return err
		}, func() {
			told(env, r, kit.T("The members are saved"))
			env.Back()
		})
	}
	most := int(limits.Value.GetMostMembers())
	return kit.Body(kit.BodyProps{
		About: kit.T("You can change the members while no reply is running. You can remove or move members from peers, but you can only add them to a new room."),
		Group: kit.T("Members"),
		Actions: []kit.Action{
			{Label: kit.T("Save"), Key: "ctrl+s", Global: true, Primary: true, Disabled: save.busy, Do: apply},
			{Label: kit.T("Add a profile"), Key: "a", Disabled: most > 0 && len(seats.Get()) >= most,
				Do: func() { addProfile(env, limits.Value.GetProfiles(), seats) }},
			{Label: kit.T("Cancel"), Do: func() { env.Back() }},
		},
	}, save.status(), seatTable(env, seats))
})

// seatsOf returns seats for a room's current members.
func seatsOf(r *roomsv1.Room) []seat {
	seats := make([]seat, len(r.GetMembers()))
	for i, m := range r.GetMembers() {
		seats[i] = seat{key: m.GetId(), member: proto.CloneOf(m), kept: true}
	}
	return seats
}
