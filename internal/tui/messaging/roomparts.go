package messaging

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// body lets the content of a dialog scroll when it is longer than the window.
func body(label string, parts ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Label: label, MinHeight: 3, TabIndex: -1}, column(parts...))
}

// formed is a form whose fields scroll and whose end stays in view, with how it went and its buttons.
func formed(label string, end element.Node, fields ...element.Node) element.Node {
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, body(label, fields...), end)
}

// ends is the end of a form: how it went, and its buttons.
func ends(said, buttons element.Node) element.Node {
	return component.Col(component.Props{FlexShrink: off}, said, buttons)
}

// members shows who sits in a room, and changes it.
var members = component.New(func(c *state.Ctx, p partProps) element.Node {
	r := p.state.GetRoom()
	changing, change := state.UseState(c, false)
	first := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return first.Current })
	if changing {
		return seating(p)
	}
	rows := make([]ui.Fact, len(r.GetMembers()))
	for i, m := range r.GetMembers() {
		who := "The profile " + m.GetProfile()
		if m.GetPeer() != "" {
			who = "The profile " + m.GetPeerProfile() + " on " + m.GetPeer()
			if m.GetPeerProfile() == "" {
				who = "An agent on " + m.GetPeer()
			}
		}
		mark, word := doing(m, p.state.GetRoom().GetStatus().GetTasks())
		rows[i] = ui.Fact{Label: "@" + flat(m.GetHandle()), Value: who, State: mark, Notes: some(clean(m.GetName()), word, clean(m.GetLinkError()))}
	}
	var commands []ui.Command
	if !p.over && !r.GetReplica() && p.limits != nil {
		commands = append(commands, ui.Can("Change the members", "", func() { change(true) }))
	}
	return body("Members", ui.Sheet(rows...), element.FragmentWithRef(first, ui.Buttons(false, append(commands, ui.Can("Close", "", p.shut))...)))
})

// seating replaces the members of a room.
var seating = component.New(func(c *state.Ctx, p partProps) element.Node {
	r := p.state.GetRoom()
	seats, set := state.UseState(c, r.GetMembers())
	edit := func(i int, do func(*roomsv1.Member)) {
		next := slices.Clone(seats)
		next[i] = proto.CloneOf(next[i])
		do(next[i])
		set(next)
	}
	save := link.Do(c, link.Act[*roomsv1.EditMembersRequest]{Name: "Change the members", Inline: true, Done: func(*roomsv1.EditMembersRequest, link.Outcome) { p.shut() },
		Call: func(ctx context.Context, conn link.Conn, m *roomsv1.EditMembersRequest) (link.Outcome, error) {
			_, err := roomsv1connect.NewRoomsServiceClient(conn).EditMembers(ctx, m)
			return link.Outcome{}, err
		}})
	least, most := int(p.limits.GetLeastMembers()), int(p.limits.GetMostMembers())
	rows := make([]element.Node, len(seats))
	for i, m := range seats {
		handle := field("Handle", "", state.Bind(m.GetHandle(), func(text string) { edit(i, func(m *roomsv1.Member) { m.Handle = text }) }))
		name := field("Name", "", state.Bind(m.GetName(), func(text string) { edit(i, func(m *roomsv1.Member) { m.Name = text }) }))
		handle.Width, name.Width, handle.Placeholder = 20, 24, m.GetProfile()
		var first element.Node = component.Input(handle)
		if i == 0 {
			first = arriving(handle)
		}
		who := cmp.Or(m.GetProfile(), strings.TrimPrefix(m.GetPeerProfile()+" on "+m.GetPeer(), " "))
		rows[i] = component.Row(component.Props{Key: cmp.Or(m.GetId(), "new "+m.GetProfile()), ColumnGap: 2, FlexWrap: style.On, AlignItems: style.End},
			ui.Title(who, ui.Line, style.Style{Width: 16}), first, component.Input(name),
			ui.Button(ui.Can("Take out", "", func() { set(slices.Delete(slices.Clone(seats), i, i+1)) }), false))
	}
	var spare []ui.Command
	for _, name := range p.limits.GetProfiles() {
		if !slices.ContainsFunc(seats, func(m *roomsv1.Member) bool { return m.GetPeer() == "" && m.GetProfile() == name }) {
			spare = append(spare, ui.Can("Add "+name, "", func() { set(append(slices.Clip(seats), &roomsv1.Member{Profile: name})) }))
		}
	}
	return component.Form(component.FormProps[struct{}]{Action: func(ctx context.Context, _ struct{}) error {
		if len(seats) < least || most > 0 && len(seats) > most {
			return errors.New("A room has from " + strconv.Itoa(least) + " to " + plural(most, "member.", "members."))
		}
		return save.Submit(ctx, &roomsv1.EditMembersRequest{Room: p.id, Revision: r.GetRevision(), Members: seats})
	}, Render: func(state.Binding[struct{}]) element.Node {
		return formed("Members", ends(went(save), sends(sendsProps{yes: "Save", busy: save.Pending(), shut: p.shut})), ui.Quiet("They answer in this order. The members can change while nobody replies. An agent on another icebath can only join when the room is made.", ui.Prose),
			component.Col(component.Props{Gap: 1}, rows...), ui.Buttons(false, spare...))
	}})
})

// shelf lists the files of a room and saves one on this computer.
var shelf = component.New(func(c *state.Ctx, p partProps) element.Node {
	words := link.Words(c)
	older, add := state.UseState(c, []*roomsv1.Attachment(nil))
	from, step := state.UseState(c, int64(-1)) // Where the next page begins, below zero before one was read, and 0 after the last.
	list := link.Load(c, func(ctx context.Context, conn link.Conn) (*roomsv1.FilesResponse, error) {
		return roomsv1connect.NewRoomsServiceClient(conn).Files(ctx, &roomsv1.FilesRequest{Room: p.id, Disbanded: true})
	}, p.id, p.Cursor())
	more := link.Do(c, link.Act[int64]{Name: "Read older files", Inline: true, Call: func(ctx context.Context, conn link.Conn, before int64) (link.Outcome, error) {
		got, err := roomsv1connect.NewRoomsServiceClient(conn).Files(ctx, &roomsv1.FilesRequest{Room: p.id, Before: before, Disbanded: true})
		if err == nil {
			add(append(slices.Clip(older), got.GetFiles()...))
			if step(0); got.GetMore() {
				step(got.GetCursor())
			}
		}
		return link.Outcome{}, err
	}})
	save := link.Task(c, link.Job[string, struct{}]{Name: "Save the file", Inline: true, Run: func(ctx context.Context, w *icebath.Client, file string, _ func(struct{})) (link.Outcome, error) {
		path, err := w.SaveRoomFile(ctx, link.In(ctx, ""), p.id, file, "")
		return link.Did("It is saved as " + path + "."), err
	}})
	named := naming(p.state.GetRoom().GetMembers())
	first := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return first.Current })
	return body("Files", ui.Outcome(save), ui.Outcome(more), ui.Show(list, func(now *roomsv1.FilesResponse) element.Node {
		all := append(slices.Clip(now.GetFiles()), older...)
		if len(all) == 0 {
			return ui.Quiet("Nobody put a file into this room yet.")
		}
		rows := make([]element.Node, len(all))
		for i, f := range all {
			from := strings.Replace(author(f.GetActor()), "You", "you", 1)
			if f.GetActor().GetKind() == "member" {
				from = named(f.GetActor().GetId())
			}
			rows[i] = component.Row(component.Props{Key: f.GetEvent() + f.GetFile().GetId(), Gap: 2, MinWidth: style.Zero}, component.Text(flat(f.GetFile().GetName()), ui.Line),
				ui.Quiet(strings.Join(some(words.Size(float64(f.GetFile().GetSize())), "from "+from, ago(words, f.GetAt())), ", "), ui.Line), ui.Button(ui.Do("Save", "", save, f.GetFile().GetId()), false))
		}
		var next element.Node
		if from > 0 || from < 0 && now.GetMore() {
			next = ui.Buttons(false, ui.Do("Older files", "", more, max(from, 0)+map[bool]int64{true: now.GetCursor()}[from < 0]))
		}
		return component.Col(component.Props{}, append(rows, next)...)
	}), element.FragmentWithRef(first, ui.Buttons(false, ui.Can("Close", "", p.shut))))
})

// routes are the answering rules the server documents, as a person says them.
var routes = map[string]string{"everyone": "Everybody", "lead": "The lead decides", "auto": "Whoever fits"}

// purpose says what a room is for and who answers in it.
var purpose = component.New(func(c *state.Ctx, p partProps) element.Node {
	type set struct{ purpose, notes, routing, lead string }
	now := p.state.GetSettings()
	save := link.Do(c, link.Act[set]{Name: "Change the room", Inline: true, Done: func(set, link.Outcome) { p.shut() }, Call: func(ctx context.Context, conn link.Conn, s set) (link.Outcome, error) {
		request := &roomsv1.ConfigureRequest{Room: p.id, Purpose: s.purpose, Notes: s.notes, Routing: &s.routing}
		if s.routing == "lead" {
			request.Lead = &s.lead
		}
		done, err := roomsv1connect.NewRoomsServiceClient(conn).Configure(ctx, request)
		return later(done.GetEvent(), ""), err
	}})
	var rules, leads component.Choices[string]
	for _, rule := range p.limits.GetRouting() {
		rules.Options = append(rules.Options, component.Choice[string]{Item: component.Item{Label: cmp.Or(routes[rule], rule)}, Value: rule})
	}
	for _, m := range p.state.GetRoom().GetMembers() {
		leads.Options = append(leads.Options, component.Choice[string]{Item: component.Item{Label: "@" + flat(m.GetHandle())}, Value: m.GetId()})
	}
	return component.Form(component.FormProps[set]{Field: component.Field[set]{Value: state.Default(set{now.GetPurpose(), now.GetNotes(), now.GetRouting(), now.GetLead()})}, Action: save.Submit, Render: func(s state.Binding[set]) element.Node {
		var lead element.Node
		if s.Get().routing == "lead" {
			lead = ui.Select(component.SelectProps[string]{Choices: leads, Placeholder: "Choose one", Field: component.Field[string]{Props: component.Props{Label: "Lead"}, Value: s.Field(func(s *set) *string { return &s.lead })}})
		}
		return formed("What the room is for", ends(went(save), sends(sendsProps{yes: "Save", busy: save.Pending(), shut: p.shut})), arriving(field("What the room is for", "Every member reads it.", s.Field(func(s *set) *string { return &s.purpose }))),
			component.TextArea(component.TextAreaProps{Rows: 3, MaxRows: 8, TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: "Notes for everybody"}, Value: s.Field(func(s *set) *string { return &s.notes })}}}),
			component.RadioGroup(component.RadioGroupProps[string]{Choices: rules, Field: component.Field[string]{Props: component.Props{Label: "Who answers a message that asks nobody by name"}, Value: s.Field(func(s *set) *string { return &s.routing })}}), lead)
	}})
})

// giving is a room given up to the icebath that took it over.
type giving struct{ authority, epoch string }

// sharing shows which icebaths have a room: its copies, or its host, and who hosted it before.
var sharing = component.New(func(c *state.Ctx, p partProps) element.Node {
	r := p.state.GetRoom()
	first := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return first.Current })
	has := copies(p)
	if r.GetReplica() {
		has = copied(p)
	}
	return body("Who has the room", element.FragmentWithRef(first, ui.Buttons(false, ui.Can("Close", "", p.shut))), has, hosts(p))
})

var copies = component.New(func(c *state.Ctx, p partProps) element.Node {
	words := link.Words(c)
	list := link.Load(c, func(ctx context.Context, conn link.Conn) (*roomsv1.PeersResponse, error) {
		return roomsv1connect.NewRoomsServiceClient(conn).Peers(ctx, &roomsv1.PeersRequest{Room: p.id})
	}, p.id)
	state.UseInterval(c, often, list.Reload)
	share := link.Do(c, link.Act[string]{Name: "Share the room", Inline: true, Done: func(string, link.Outcome) { list.Reload() }, Ask: func(peer string) *link.Question {
		return &link.Question{Title: "Share it with " + peer + "?", Text: "Everything said in this room goes to " + peer + ", and people there can write in it.", Yes: "Share it", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, peer string) (link.Outcome, error) {
		done, err := roomsv1connect.NewRoomsServiceClient(conn).Share(ctx, &roomsv1.ShareRequest{Room: p.id, Peer: peer})
		if why := done.GetShare().GetError(); why != "" {
			return link.Outcome{Tone: link.Warned, Said: peer + " has not taken the room yet.", Detail: clean(why)}, err
		}
		return link.Did(peer + " gets a copy of the room."), err
	}})
	unshare := link.Do(c, link.Act[string]{Name: "Stop sharing", Inline: true, Done: func(string, link.Outcome) { list.Reload() }, Ask: func(peer string) *link.Question {
		return &link.Question{Title: "Stop sharing with " + peer + "?", Text: "The copy on " + peer + " goes on its next sync. What was read there stays read.", Yes: "Stop sharing", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, peer string) (link.Outcome, error) {
		_, err := roomsv1connect.NewRoomsServiceClient(conn).Unshare(ctx, &roomsv1.UnshareRequest{Room: p.id, Peer: peer})
		return link.Did(peer + " loses its copy as soon as it is reached."), err
	}})
	return column(ui.Outcome(share), ui.Outcome(unshare), ui.Show(list, func(now *roomsv1.PeersResponse) element.Node {
		if len(now.GetPeers()) == 0 {
			return ui.Quiet("No other icebath is paired with this one. Pair one on the page Other icebaths to share this room with the people there.", ui.Prose)
		}
		rows := make([]element.Node, len(now.GetPeers()))
		for i, peer := range now.GetPeers() {
			var s *roomsv1.Share
			for _, one := range now.GetShares() {
				if one.GetPeer() == peer.GetName() {
					s = one
				}
			}
			mark, word, k := ui.Off, "not shared", ui.Do("Share with "+peer.GetName(), "", share, peer.GetName())
			switch {
			case !peer.GetKeyed():
				mark, word = ui.Attention, "needs a key"
				k.Disabled = true
			case s.GetRemoving():
				mark, word = ui.Working, "is being removed"
				k.Disabled = true
			case s.GetError() != "":
				mark, word, k = ui.Failed, "is not copied. "+clean(s.GetError()), ui.Do("Stop sharing with "+peer.GetName(), "", unshare, peer.GetName())
			case s != nil:
				mark, word, k = ui.Good, strings.Join(some("has a copy", ago(words, s.GetSynced())), ", "), ui.Do("Stop sharing with "+peer.GetName(), "", unshare, peer.GetName())
			}
			k.Disabled = k.Disabled || p.over && s == nil
			rows[i] = component.Row(component.Props{Key: peer.GetName(), ColumnGap: 2, FlexWrap: style.On}, ui.Status(mark, peer.GetName()+" "+word), ui.Button(k, false))
		}
		return component.Col(component.Props{}, rows...)
	}))
})

// copied shows how a copy of a room another icebath hosts keeps up with it, and hosts the room here when that one is gone.
var copied = component.New(func(c *state.Ctx, p partProps) element.Node {
	words := link.Words(c)
	list := link.Load(c, func(ctx context.Context, conn link.Conn) (*roomsv1.ReplicaStateResponse, error) {
		return roomsv1connect.NewRoomsServiceClient(conn).ReplicaState(ctx, &roomsv1.ReplicaStateRequest{Room: p.id})
	}, p.id)
	state.UseInterval(c, often, list.Reload)
	now, _ := list.Value()
	promote := link.Do(c, link.Act[string]{Name: "Host the room here", Inline: true, Ask: func(string) *link.Question {
		return &link.Question{Title: "Host the room here?", Text: "This icebath runs the replies from then on, and " + cmp.Or(clean(now.GetHome()), "the other host") + " has to give the room up when it is back. Do it when that host is gone for good.", Yes: "Host it here", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, why string) (link.Outcome, error) {
		done, err := roomsv1connect.NewRoomsServiceClient(conn).Promote(ctx, &roomsv1.PromoteRequest{Room: p.id, Reason: strings.TrimSpace(why)})
		if len(done.GetFailed()) > 0 {
			return link.Outcome{Tone: link.Warned, Said: "This icebath hosts the room. Some changes did not come along.", Detail: clean(strings.Join(done.GetFailed(), "\n"))}, err
		}
		return link.Did("This icebath hosts the room."), err
	}})
	return column(ui.Show(list, func(s *roomsv1.ReplicaStateResponse) element.Node {
		var waits []element.Node
		for _, q := range s.GetQueued() {
			mark, word := ui.Working, "waits for the host"
			if q.GetError() != "" {
				mark, word = ui.Failed, "was refused by the host. "+clean(q.GetError())
			}
			waits = append(waits, ui.Status(mark, cmp.Or(q.GetOpWords(), q.GetOp())+" "+word))
		}
		return column(facts(ui.Fact{Label: "Host", Value: clean(cmp.Or(s.GetHome(), s.GetAuthority()))}, ui.Fact{Label: "Address", Value: clean(s.GetUrl())}, ui.Fact{Label: "Copied", Value: cmp.Or(ago(words, s.GetSynced()), "Not yet")},
			ui.Fact{Label: "Has", Value: words.Number(int(s.GetKept())) + " of " + words.Number(int(s.GetKnown())) + " events"}), component.Col(component.Props{}, waits...))
	}), component.Form(component.FormProps[string]{Action: promote.Submit, Render: func(why state.Binding[string]) element.Node {
		return section("When the host is gone", component.Input(field("Why this icebath takes the room", "Everybody in the room reads it.", why)), went(promote), sends(sendsProps{yes: "Host it here", busy: promote.Pending()}))
	}}))
})

// hosts shows who hosted a room and what each host reported, and gives the room up to one that took it over.
var hosts = component.New(func(c *state.Ctx, p partProps) element.Node {
	words, copyTo := link.Words(c), useCopy(c)
	r := p.state.GetRoom()
	history := link.Load(c, func(ctx context.Context, conn link.Conn) (*roomsv1.WorkResponse, error) {
		return roomsv1connect.NewRoomsServiceClient(conn).Work(ctx, &roomsv1.WorkRequest{Room: p.id})
	}, p.id, r.GetEpoch())
	demote := link.Do(c, link.Act[giving]{Name: "Give the room up", Inline: true, Ask: func(giving) *link.Question {
		return &link.Question{Title: "Give the room up?", Text: "This icebath stops running its replies and writes nothing more into it. The icebath you name goes on with it.", Yes: "Give it up", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, g giving) (link.Outcome, error) {
		epoch, err := strconv.ParseInt(strings.TrimSpace(g.epoch), 10, 64)
		if err != nil {
			return link.Outcome{Tone: link.Broke, Said: "Its turn is a whole number."}, nil
		}
		_, err = roomsv1connect.NewRoomsServiceClient(conn).Demote(ctx, &roomsv1.DemoteRequest{Room: p.id, Authority: strings.TrimSpace(g.authority), Epoch: epoch})
		return link.Did("Another icebath hosts the room."), err
	}})
	called := func(id string) string {
		if id == p.limits.GetAuthority() && id != "" {
			return "This icebath"
		}
		return id
	}
	var give element.Node
	if r.GetHere() && !p.over {
		give = component.Form(component.FormProps[giving]{Action: demote.Submit, Render: func(g state.Binding[giving]) element.Node {
			who := field("ID of the new host", "", g.Field(func(g *giving) *string { return &g.authority }))
			turn := field("Its turn", "", g.Field(func(g *giving) *string { return &g.epoch }))
			who.Required, turn.Required = true, true
			return section("When another icebath took it over", ui.Quiet("While this icebath was away, another one may have taken the room. Give it up with what that one shows here: its ID and its turn.", ui.Prose),
				component.Input(who), component.Input(turn), went(demote), sends(sendsProps{yes: "Give it up", busy: demote.Pending()}))
		}})
	}
	return column(section("Who hosted it", ui.Show(history, func(h *roomsv1.WorkResponse) element.Node {
		var all []ui.Fact
		var ids []ui.Command
		for _, s := range h.GetSpans() {
			f := ui.Fact{Label: "Turn " + strconv.FormatInt(s.GetEpoch(), 10), Value: called(s.GetAuthority()), Notes: []string{"From event " + strconv.FormatInt(s.GetFrom(), 10)}}
			for _, e := range h.GetRecords() {
				if e.GetAuthority() == s.GetAuthority() && e.GetEpoch() == s.GetEpoch() {
					f.Notes = append(f.Notes, "Read up to event "+strconv.FormatInt(e.GetThrough(), 10)+", "+plural(len(e.GetTasks()), "open reply", "open replies")+", reported "+ago(words, e.GetCaptured()))
					f.Notes = append(f.Notes, some(e.GetPartialWords(), strings.Join(e.GetLimits(), " "))...)
				}
			}
			all = append(all, f)
			if s.GetAuthority() == p.limits.GetAuthority() && len(ids) == 0 {
				ids = append(ids, ui.Can("Copy the ID of this icebath", "", func() { copyTo("the ID", s.GetAuthority()) }))
			}
		}
		return component.Col(component.Props{}, ui.Sheet(all...), ui.Buttons(false, ids...))
	})), give)
})
