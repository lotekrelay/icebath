package views

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	roomsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// roomsRoomDialog gives a dialog about one room its room and the way to close it.
type roomsRoomDialog struct {
	// room is the room the dialog is about
	room *roomsv1.Room
	// close closes the dialog
	close func()
}

// roomsWaiting draws a dialog that waits for what it needs from the server, or says why that could not be read.
func roomsWaiting(th m.Theme, winW int, title, problem string, close func()) m.Node {
	var body m.Node = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
	if problem != "" {
		body = m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	}
	return m.Dialog(m.DialogProps{Open: true, Title: title, Width: kit.DialogWidth(winW, 60), OnClose: close}, body)
}

// roomsSettings is the form that changes a room's purpose, its shared notes, who answers, and its lead.
var roomsSettings = m.Component(func(c *m.Ctx, p roomsRoomDialog) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	id := p.room.GetId()
	caps := kit.UseLoad(c, roomsLimits, nil)
	held := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*roomsv1.SettingsResponse, error) {
		return roomsService(conn).Settings(ctx, &roomsv1.SettingsRequest{Room: id})
	}, nil, id)
	title := w.T("Edit %s", kit.OneLine(cmp.Or(p.room.GetName(), id)))
	if !caps.Ready || !held.Ready {
		return roomsWaiting(th, win.W, title, cmp.Or(held.Problem, caps.Problem), p.close)
	}
	set := held.Value.GetSettings()
	routes := make([]kit.Option, 0, len(caps.Value.GetRouting())+1)
	known := false
	for _, mode := range caps.Value.GetRouting() {
		known = known || mode == set.GetRouting()
		routes = append(routes, kit.Option{Value: mode, Title: roomsRouting(w, mode)})
	}
	if !known && set.GetRouting() != "" {
		routes = append(routes, kit.Option{Value: set.GetRouting(), Title: roomsRouting(w, set.GetRouting())})
	}
	leads := []kit.Option{{Value: "", Title: w.T("No lead")}}
	for _, member := range p.room.GetMembers() {
		leads = append(leads, kit.Option{Value: member.GetId(), Title: roomsMemberName(member), About: "@" + member.GetHandle()})
	}
	return kit.Form(kit.FormProps{
		Title: title, Action: w.T("Save"), Close: p.close,
		About: w.T("Changes take effect with the next message."),
		Fields: []kit.Field{
			{Key: "purpose", Label: w.T("Purpose"), Kind: kit.FieldLong, Value: set.GetPurpose(),
				Help: w.T("Every member reads it before each reply, so describe the room's goal here.")},
			{Key: "notes", Label: w.T("Shared notes"), Kind: kit.FieldLong, Value: set.GetNotes(),
				Help: w.T("Notes every member reads, such as decisions or rules.")},
			{Key: "routing", Label: w.T("Who answers"), Kind: kit.FieldChoice, Options: routes, Value: set.GetRouting(),
				Help: w.T("Who answers a message that addresses no one with @.")},
			{Key: "lead", Label: w.T("Lead"), Kind: kit.FieldChoice, Options: leads, Value: set.GetLead(),
				Help: w.T("The member who picks who answers, when the lead picks.")},
		},
		Submit: func(_ context.Context, values map[string]string) error {
			request := &roomsv1.ConfigureRequest{Room: id, Id: uuid.NewString(), Purpose: strings.TrimSpace(values["purpose"]),
				Notes: strings.TrimSpace(values["notes"])}
			if routing := values["routing"]; routing != set.GetRouting() {
				request.Routing = &routing
			}
			if lead := values["lead"]; lead != set.GetLead() {
				request.Lead = &lead
			}
			_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*roomsv1.ConfigureResponse, error) {
				return roomsService(conn).Configure(ctx, request)
			})
			return err
		},
	})
})

// roomsMembers is the form that changes who sits in a room: the members it keeps and the local profiles it seats.
var roomsMembers = m.Component(func(c *m.Ctx, p roomsRoomDialog) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	id := p.room.GetId()
	caps := kit.UseLoad(c, roomsLimits, nil)
	title := w.T("Who sits in %s", kit.OneLine(cmp.Or(p.room.GetName(), id)))
	if !caps.Ready {
		return roomsWaiting(th, win.W, title, caps.Problem, p.close)
	}
	seated := map[string]bool{}
	fields := make([]kit.Field, 0, len(p.room.GetMembers())+len(caps.Value.GetProfiles()))
	for _, member := range p.room.GetMembers() {
		if member.GetPeer() == "" {
			seated[member.GetProfile()] = true
		}
		fields = append(fields, kit.Field{Key: "keep:" + member.GetId(), Label: w.T("Keep %s", roomsMemberLabel(w, member)),
			Kind: kit.FieldToggle, Value: "true"})
	}
	for _, profile := range caps.Value.GetProfiles() {
		if !seated[profile] {
			fields = append(fields, kit.Field{Key: "seat:" + profile, Label: w.T("Seat %s", profile), Kind: kit.FieldToggle, Value: "false"})
		}
	}
	return kit.Form(kit.FormProps{
		Title: title, Action: w.T("Save"), Close: p.close, Fields: fields,
		About: w.T("Members change while the room is idle. A member on a peer keeps its seat or leaves, and new members come from this "+
			"icebath. A room seats %d to %d members.", caps.Value.GetLeastMembers(), caps.Value.GetMostMembers()),
		Submit: func(_ context.Context, values map[string]string) error {
			members := make([]*roomsv1.Member, 0, len(fields))
			for _, member := range p.room.GetMembers() {
				if values["keep:"+member.GetId()] == "true" {
					members = append(members, member)
				}
			}
			for _, profile := range caps.Value.GetProfiles() {
				if !seated[profile] && values["seat:"+profile] == "true" {
					members = append(members, &roomsv1.Member{Profile: profile})
				}
			}
			if err := roomsSeats(w, caps.Value, len(members)); err != nil {
				return err
			}
			_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*roomsv1.EditMembersResponse, error) {
				return roomsService(conn).EditMembers(ctx, &roomsv1.EditMembersRequest{Room: id, Id: uuid.NewString(), Revision: p.room.GetRevision(),
					Members: members})
			})
			return err
		},
	})
})

// roomsShare lists the peers a room hosted here can be shared with and how each copy is doing, and shares the room or stops sharing it.
var roomsShare = m.Component(func(c *m.Ctx, p roomsRoomDialog) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	win := m.UseWindowSize(c)
	id, name := p.room.GetId(), kit.OneLine(cmp.Or(p.room.GetName(), p.room.GetId()))
	peers := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*roomsv1.PeersResponse, error) {
		return roomsService(conn).Peers(ctx, &roomsv1.PeersRequest{Room: id})
	}, nil, id)
	busy, setBusy := m.UseState(c, "")
	problem, setProblem := m.UseState(c, "")
	life := m.UseRef(c, app.Context())
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		return cancel
	}, m.OnMount)
	share := func(peer string) {
		if busy != "" {
			return
		}
		ctx := life.Current
		setBusy(peer)
		setProblem("")
		go func() {
			_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*roomsv1.ShareResponse, error) {
				return roomsService(conn).Share(ctx, &roomsv1.ShareRequest{Room: id, Peer: peer})
			})
			if ctx.Err() != nil {
				return
			}
			setBusy("")
			if err != nil {
				setProblem(app.Say(err))
				return
			}
			peers.Reload()
		}()
	}
	unshare := func(peer string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop sharing %s with %s?", name, peer), Danger: true, Action: w.T("Stop sharing"),
				Close: close, About: w.T("The peer removes its copy at the next sync, and its users can no longer read or take part in the room."),
				Run: func(context.Context) error {
					_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*roomsv1.UnshareResponse, error) {
						return roomsService(conn).Unshare(ctx, &roomsv1.UnshareRequest{Room: id, Peer: peer, RequestId: uuid.NewString()})
					})
					if err == nil {
						peers.Reload()
					}
					return err
				}})
		})
	}
	rows := make([]m.Node, 0, 8)
	switch {
	case !peers.Ready && peers.Problem != "":
		rows = append(rows, m.Text(peers.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	case !peers.Ready:
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	default:
		if reach := peers.Value.GetReachedAt(); reach != "" {
			rows = append(rows, kit.Quiet(th, w.T("Peers reach this icebath at %s.", reach)))
		} else {
			rows = append(rows, m.Row(m.Props{Key: "reach", Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
				m.Text(w.T("Peers reach this icebath at the public address in the server settings, which is not set yet."),
					m.NewStyle().Flex(1).MinW(0).FGColor(th.Warning).WrapMode(m.WrapWord)),
				m.Button(m.ButtonProps{ID: "rooms-share-reach", Label: w.T("Set the address"), Variant: m.ButtonFlat, Compact: true,
					OnClick: func() { nav.Setting("server.public_url") }}),
			))
		}
		shares := map[string]*roomsv1.Share{}
		for _, held := range peers.Value.GetShares() {
			shares[held.GetPeer()] = held
		}
		listed := map[string]bool{}
		for _, peer := range peers.Value.GetPeers() {
			listed[peer.GetName()] = true
			rows = append(rows, roomsPeerRow(th, w, peer, shares[peer.GetName()], busy == peer.GetName(), share, unshare))
		}
		for _, held := range peers.Value.GetShares() {
			if !listed[held.GetPeer()] {
				rows = append(rows, roomsPeerRow(th, w, &roomsv1.Peer{Name: held.GetPeer(), Keyed: true}, held, busy == held.GetPeer(), share, unshare))
			}
		}
		if len(peers.Value.GetPeers()) == 0 && len(peers.Value.GetShares()) == 0 {
			rows = append(rows, m.Row(m.Props{Key: "none", Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
				m.Text(w.T("No peer is set up yet. Set a peer up, then share the room with it."),
					m.NewStyle().Flex(1).MinW(0).FGColor(th.FGSecondary).WrapMode(m.WrapWord)),
				m.Button(m.ButtonProps{ID: "rooms-share-peers", Label: w.T("Peers"), Variant: m.ButtonFlat, Compact: true,
					OnClick: func() { nav.Open("peers", "") }}),
			))
		}
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Share %s", name), Width: kit.DialogWidth(win.W, 88), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "rooms-share-close", Label: w.T("Close"), Variant: m.ButtonFlat, Compact: true, OnClick: p.close})),
	}, m.ScrollView(m.ScrollViewProps{Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)))
})

// roomsPeerRow draws a peer a room can be shared with: where it is, how its copy is doing, and the button that shares the room with it
// or stops sharing it.
func roomsPeerRow(th m.Theme, w *lang.Language, peer *roomsv1.Peer, share *roomsv1.Share, busy bool, start, stop func(peer string)) m.Node {
	name := peer.GetName()
	tone := core.ToneInfo
	switch {
	case share == nil:
	case share.GetError() != "":
		tone = core.ToneError
	case share.GetRemoving():
		tone = core.ToneWarn
	default:
		tone = core.ToneGood
	}
	var button m.Node
	switch {
	case share == nil:
		button = m.Button(m.ButtonProps{ID: "rooms-share-" + name, Label: w.T("Share"), Variant: m.ButtonSolid, Compact: true, Loading: busy,
			Disabled: !peer.GetKeyed(), OnClick: func() { start(name) }})
	case !share.GetRemoving():
		button = m.Button(m.ButtonProps{ID: "rooms-unshare-" + name, Label: w.T("Stop sharing"), Variant: m.ButtonFlat, Role: m.RoleDanger,
			Compact: true, OnClick: func() { stop(name) }})
	}
	var notes []string
	if profile := peer.GetProfile(); profile != "" {
		notes = append(notes, w.T("as %s", profile))
	}
	if !peer.GetKeyed() {
		notes = append(notes, w.T("sharing needs a stored key for this peer"))
	}
	if note := kit.OneLine(peer.GetNote()); note != "" {
		notes = append(notes, note)
	}
	rows := []m.Node{m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
		kit.Dot(th, tone),
		m.Text(name, kit.Line().FGColor(th.FG).Shrink(1).MinW(4)),
		m.Text(peer.GetUrl(), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
		button,
	)}
	if len(notes) > 0 {
		rows = append(rows, m.Text(strings.Join(notes, "  ·  "), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord).PadTRBL(0, 0, 0, 2)))
	}
	if share != nil {
		rows = append(rows, m.Text(roomsShareWords(w, share), m.NewStyle().FGColor(kit.Tone(th, tone)).WrapMode(m.WrapWord).PadTRBL(0, 0, 0, 2)))
	}
	return m.Col(m.Props{Key: "peer:" + name, Style: m.NewStyle().WPct(100)}, rows...)
}

// roomsHost shows who hosted a room and what each host reported, how a copy syncs with its host, and the ways to host a copy here or
// to give a room hosted here to the icebath that took it over.
var roomsHost = m.Component(func(c *m.Ctx, p roomsRoomDialog) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	win := m.UseWindowSize(c)
	room := p.room
	id, name, replica := room.GetId(), kit.OneLine(cmp.Or(room.GetName(), room.GetId())), room.GetReplica()
	work := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*roomsv1.WorkResponse, error) {
		return roomsService(conn).Work(ctx, &roomsv1.WorkRequest{Room: id})
	}, nil, id)
	copied := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*roomsv1.ReplicaStateResponse, error) {
		if !replica {
			return nil, nil
		}
		return roomsService(conn).ReplicaState(ctx, &roomsv1.ReplicaStateRequest{Room: id})
	}, nil, id, replica)

	rows := make([]m.Node, 0, 8)
	waiting := func(problem string) {
		if problem != "" {
			rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
			return
		}
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	}
	if replica {
		if copied.Ready {
			held := copied.Value
			rows = append(rows, kit.Facts([]kit.Fact{
				{Name: w.T("Host"), Value: cmp.Or(held.GetHome(), held.GetAuthority())},
				{Name: w.T("Host address"), Value: held.GetUrl(), Code: true},
				{Name: w.T("Host installation"), Value: held.GetAuthority(), Code: true},
				{Name: w.T("Shared through"), Value: held.GetThrough()},
				{Name: w.T("Events here"), Value: w.T("%s of %s", w.Number(held.GetKept()), w.Number(held.GetKnown()))},
				{Name: w.T("Last sync"), Value: roomsSince(w, held.GetSynced())},
			}))
			var queued, refused []string
			for _, change := range held.GetQueued() {
				what := kit.OneLine(cmp.Or(change.GetOpWords(), change.GetOp()))
				if failed := kit.OneLine(change.GetError()); failed != "" {
					refused = append(refused, what+": "+failed)
					continue
				}
				queued = append(queued, strings.TrimSpace(what+"  "+roomsSince(w, change.GetQueued())))
			}
			rows = append(rows,
				kit.Part(th, w.T("Changes waiting for the host"), kit.Items(th, core.ToneInfo, queued...)),
				kit.Part(th, w.T("Changes the host refused"), kit.Items(th, core.ToneError, refused...)),
				kit.Part(th, w.T("Host report"), roomsEvidence(th, w, held.GetWork())),
			)
		} else {
			waiting(copied.Problem)
		}
	}
	if work.Ready {
		spans := make([]string, 0, len(work.Value.GetSpans()))
		for _, span := range work.Value.GetSpans() {
			spans = append(spans, w.T("%s at epoch %d, from event %d", span.GetAuthority(), span.GetEpoch(), span.GetFrom()))
		}
		rows = append(rows, kit.Part(th, w.T("Hosts"), kit.Items(th, core.ToneInfo, spans...)))
		for n, record := range work.Value.GetRecords() {
			rows = append(rows, m.Box(m.Props{Key: "record:" + strconv.Itoa(n), Style: m.NewStyle().WPct(100)},
				kit.Part(th, w.T("Work at %s, epoch %d", record.GetAuthority(), record.GetEpoch()), roomsEvidence(th, w, record))))
		}
	} else {
		waiting(work.Problem)
	}

	over := off(room.GetDisbanded() != nil, w.T("The room was disbanded."))
	promote := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Host %s here?", name), Action: w.T("Host here"), Close: close,
				About: w.T("This icebath becomes the room's host at the next epoch, and the changes queued here apply. The host so far steps " +
					"down at its next sync."),
				Hint: w.T("Why, for the room's log"),
				Submit: func(_ context.Context, why string) error {
					done, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*roomsv1.PromoteResponse, error) {
						return roomsService(conn).Promote(ctx, &roomsv1.PromoteRequest{Room: id, Reason: strings.TrimSpace(why), RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					said, tone := w.T("This icebath hosts %s at epoch %d.", name, done.GetEpoch()), core.ToneGood
					if n := int(done.GetApplied()); n > 0 {
						said += " " + w.N(n, "%d queued change applied.", "%d queued changes applied.", n)
					}
					if failed := done.GetFailed(); len(failed) > 0 {
						said, tone = said+" "+strings.Join(failed, " "), core.ToneWarn
					}
					app.Notify(core.Note{Tone: tone, Title: w.T("Rooms"), Text: said})
					work.Reload()
					copied.Reload()
					return nil
				}})
		})
	}
	demote := func() {
		authority, epoch := "", int64(0)
		newer := func(host string, since int64) {
			if host != "" && host != room.GetAuthority() && since > room.GetEpoch() && since > epoch {
				authority, epoch = host, since
			}
		}
		for _, span := range work.Value.GetSpans() {
			newer(span.GetAuthority(), span.GetEpoch())
		}
		for _, record := range work.Value.GetRecords() {
			newer(record.GetAuthority(), record.GetEpoch())
		}
		given := ""
		if epoch > 0 {
			given = strconv.FormatInt(epoch, 10)
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Hand %s over", name), Action: w.T("Continue"), Close: close,
				About: w.T("Hand the room to the icebath that took it over at a newer epoch, so nothing more commits here."),
				Fields: []kit.Field{
					{Key: "authority", Label: w.T("Installation"), Value: authority, Needed: true,
						Help: w.T("The icebath that hosts the room now, by its installation ID.")},
					{Key: "epoch", Label: w.T("Epoch"), Value: given, Needed: true, Hint: "2",
						Help: w.T("The hosting epoch there, 2 or more.")},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					to := strings.TrimSpace(values["authority"])
					at, err := strconv.ParseInt(strings.TrimSpace(values["epoch"]), 10, 64)
					if err != nil || at < 2 {
						return errors.New(w.T("The epoch is a whole number of 2 or more."))
					}
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Hand %s to %s?", name, to), Danger: true, Action: w.T("Hand over"), Close: close,
							About: w.T("Nothing more commits here, member seats on peers are recalled and the work here stops. New messages go to that " +
								"icebath."),
							Run: func(context.Context) error {
								_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*roomsv1.DemoteResponse, error) {
									return roomsService(conn).Demote(ctx, &roomsv1.DemoteRequest{Room: id, Authority: to, Epoch: at})
								})
								if err == nil {
									work.Reload()
								}
								return err
							}})
					})
					return nil
				}})
		})
	}
	var acts []kit.Action
	if replica {
		acts = append(acts, kit.Action{Title: w.T("Host here"), Main: true, Off: over, Run: promote})
	}
	if room.GetHere() {
		acts = append(acts, kit.Action{Title: w.T("Hand over"), Danger: true, Off: over, Run: demote})
	}
	acts = append(acts, kit.Action{Title: w.T("Refresh"), Run: func() {
		work.Reload()
		copied.Reload()
	}}, kit.Action{Title: w.T("Close"), Run: p.close})
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Hosting %s", name), Width: kit.DialogWidth(win.W, 100), OnClose: p.close, HideClose: true,
		Footer: kit.Buttons("rooms-host", acts...),
	}, m.ScrollView(m.ScrollViewProps{ID: "rooms-host", Focusable: true, AutoFocus: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)))
})

// roomsEvidence draws one host's report on a room's work: how far it read, the replies it had not finished and the runs on peers.
func roomsEvidence(th m.Theme, w *lang.Language, record *roomsv1.Evidence) m.Node {
	if record == nil {
		return nil
	}
	stop := ""
	if seq := record.GetStopSeq(); seq > 0 {
		stop = w.T("at event %d", seq)
	}
	lines := make([]string, 0, len(record.GetTasks())+len(record.GetRuns()))
	for _, task := range record.GetTasks() {
		lines = append(lines, w.T("%s: %s, attempt %d", cmp.Or(task.GetAnswers(), task.GetMember()), roomsStatusWord(w, task.GetStatus()),
			task.GetGeneration()))
	}
	for _, run := range record.GetRuns() {
		lines = append(lines, w.T("Run %s on %s for %s, attempt %d", run.GetRun(), run.GetInstallation(), run.GetProfile(), run.GetGeneration()))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)},
		kit.Facts([]kit.Fact{
			{Name: w.T("Read through"), Value: w.T("event %d", record.GetThrough())},
			{Name: w.T("Revision"), Value: w.Number(record.GetRevision())},
			{Name: w.T("Reported"), Value: roomsSince(w, record.GetCaptured())},
			{Name: w.T("Last stop"), Value: stop},
			{Name: w.T("Incomplete"), Value: kit.OneLine(cmp.Or(record.GetPartialWords(), record.GetPartial())), Tone: core.ToneWarn},
		}),
		kit.Items(th, core.ToneInfo, lines...),
		kit.Items(th, core.ToneWarn, record.GetLimits()...),
	)
}

// roomsFilesProps are the inputs a list of room files draws.
type roomsFilesProps struct {
	// room is the room the files belong to
	room *roomsv1.Room
	// act saves the file the user picks
	act roomsAct
	// close closes the list
	close func()
}

// roomsFiles lists every file a room's messages and replies carried, newest first, and saves the file the user picks.
var roomsFiles = m.Component(func(c *m.Ctx, p roomsFilesProps) m.Node {
	w := kit.UseWords(c)
	id, name := p.room.GetId(), kit.OneLine(cmp.Or(p.room.GetName(), p.room.GetId()))
	files := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]*roomsv1.Attachment, error) {
		var all []*roomsv1.Attachment
		for before := int64(0); ; {
			page, err := roomsService(conn).Files(ctx, &roomsv1.FilesRequest{Room: id, Before: before, Disbanded: true})
			if err != nil {
				return nil, err
			}
			all = append(all, page.GetFiles()...)
			if !page.GetMore() || page.GetCursor() <= 0 || page.GetCursor() == before {
				return all, nil
			}
			before = page.GetCursor()
		}
	}, nil, id)
	cast := roomsCast{}
	for _, member := range p.room.GetMembers() {
		cast[member.GetId()] = member
	}
	options := make([]kit.Option, 0, len(files.Value))
	for n, carried := range files.Value {
		file := carried.GetFile()
		about := []string{roomsActor(w, carried.GetActor()), roomsFileNote(w, file)}
		if len(carried.GetTo()) > 0 {
			about = append(about, w.T("for %s", cast.names(w, carried.GetTo())))
		}
		group := ""
		if at := roomsTime(carried.GetAt()); !at.IsZero() {
			group = kit.Day(w, at)
		}
		options = append(options, kit.Option{Value: strconv.Itoa(n), Title: kit.OneLine(cmp.Or(file.GetName(), file.GetId())),
			About: strings.Join(about, "  ·  "), Badge: roomsSince(w, carried.GetAt()), Group: group})
	}
	problem := files.Problem
	if files.Ready && len(files.Value) == 0 && problem == "" {
		problem = w.T("No message in the room carried a file yet.")
	}
	return kit.Pick(kit.PickProps{Title: w.T("Files in %s", name), Options: options, Loading: !files.Ready, Problem: problem, Close: p.close,
		Submit: func(_ context.Context, value string) error {
			if n, err := strconv.Atoi(value); err == nil && n >= 0 && n < len(files.Value) {
				p.act.save(id, files.Value[n].GetFile())
			}
			return nil
		}})
})

// roomsSeats says what to change when a room would seat fewer or more members than this icebath allows, and nothing when n fits.
func roomsSeats(w *lang.Language, limits *roomsv1.CapabilitiesResponse, n int) error {
	least, most := int(limits.GetLeastMembers()), int(limits.GetMostMembers())
	switch {
	case least > 0 && n < least:
		return errors.New(w.N(least, "A room seats at least %d member. Seat more members.", "A room seats at least %d members. Seat more members.",
			least))
	case most > 0 && n > most:
		return errors.New(w.N(most, "A room seats at most %d member. Seat fewer members.", "A room seats at most %d members. Seat fewer members.",
			most))
	}
	return nil
}

// roomsPathProps are the inputs a picker draws when it picks a file or a folder on this host.
type roomsPathProps struct {
	// title says what is picked, and about explains it
	title, about string
	// folders picks a folder instead of a file
	folders bool
	// start is the folder the picker opens in
	start string
	// pick takes the path picked. The picker stays open and shows the problem when it fails
	pick func(ctx context.Context, path string) error
	// close closes the picker
	close func()
}

// roomsPath lets the user pick a file or a folder on this host in a dialog, passes the path on, and shows what went wrong when
// that fails.
var roomsPath = m.Component(func(c *m.Ctx, p roomsPathProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	win := m.UseWindowSize(c)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	here, setHere := m.UseState(c, cmp.Or(p.start, "."))
	life := m.UseRef(c, app.Context())
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		return cancel
	}, m.OnMount)
	take := func(path string) {
		if busy || path == "" {
			return
		}
		ctx := life.Current
		setBusy(true)
		setProblem("")
		go func() {
			if err := p.pick(ctx, path); err != nil {
				if ctx.Err() != nil {
					return
				}
				setBusy(false)
				setProblem(app.Say(err))
				return
			}
			if ctx.Err() == nil {
				p.close()
			}
		}()
	}
	rows := make([]m.Node, 0, 4)
	if p.about != "" {
		rows = append(rows, kit.Quiet(th, p.about))
	}
	rows = append(rows, m.FilePicker(m.FilePickerProps{
		DefaultDir: cmp.Or(p.start, "."), FileAllowed: !p.folders, DirAllowed: p.folders, ShowSize: true,
		Height: max(6, min(18, win.H-16)), ID: "rooms-path", AutoFocus: true, OnSelect: take,
		OnHighlight: func(path string) { setHere(filepath.Dir(path)) },
		Style:       m.NewStyle().WPct(100),
	}))
	if busy {
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Working")}))
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	foot := make([]m.Node, 0, 3)
	if p.folders {
		foot = append(foot, m.Text(w.T("Into %s", kit.Tilde(here)), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)))
	}
	foot = append(foot, m.Button(m.ButtonProps{ID: "rooms-path-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, OnClick: p.close}))
	if p.folders {
		foot = append(foot, m.Button(m.ButtonProps{ID: "rooms-path-here", Label: w.T("Save here"), Variant: m.ButtonSolid, Compact: true,
			Loading: busy, OnClick: func() { take(here) }}))
	}
	return m.Dialog(m.DialogProps{Open: true, Title: p.title, Width: kit.DialogWidth(win.W, 96), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd).Align(m.AlignCenter)}, foot...),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})

// roomsCreateProps are the new room form's inputs.
type roomsCreateProps struct {
	// words are what /rooms new was given: the name, then the profiles to seat, with peer/profile for a member on a peer
	words []string
	// made hears the new room's ID
	made func(id string)
	// close closes the form
	close func()
}

// roomsCreate is the form for a new room: its name, the local profiles it seats, and the members it seats from peers.
var roomsCreate = m.Component(func(c *m.Ctx, p roomsCreateProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	caps := kit.UseLoad(c, roomsLimits, nil)
	peers := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*roomsv1.PeersResponse, error) {
		return roomsService(conn).Peers(ctx, &roomsv1.PeersRequest{})
	}, nil)
	title := w.T("New room")
	if !caps.Ready {
		return roomsWaiting(th, win.W, title, caps.Problem, p.close)
	}
	limits := caps.Value
	name, given, remote := "", map[string]bool{}, []string(nil)
	for n, word := range p.words {
		switch {
		case n == 0:
			name = word
		case strings.Contains(word, "/"):
			remote = append(remote, word)
		default:
			given[word] = true
		}
	}
	fields := []kit.Field{{Key: "name", Label: w.T("Name"), Hint: w.As("example name", "review"), Value: name, Needed: true,
		Help: w.N(int(limits.GetNameChars()), "Up to %d character.", "Up to %d characters.", int(limits.GetNameChars()))}}
	// A room that needs every profile here seats them all from the start, so the form is ready to send.
	every := len(p.words) <= 1 && len(limits.GetProfiles()) <= int(limits.GetLeastMembers())
	for _, profile := range limits.GetProfiles() {
		fields = append(fields, kit.Field{Key: "seat:" + profile, Label: w.T("Seat %s", profile), Kind: kit.FieldToggle,
			Value: strconv.FormatBool(given[profile] || every)})
	}
	// The form asks for members from peers only when a peer is set up or the typed words give a member on a peer.
	if limits.GetPeers() && (len(peers.Value.GetPeers()) > 0 || len(remote) > 0) {
		help := w.T("Write peer/profile for each member, separated by spaces. A peer name with a slash and no profile seats the peer's default profile.")
		names := make([]string, 0, len(peers.Value.GetPeers()))
		for _, peer := range peers.Value.GetPeers() {
			names = append(names, peer.GetName())
		}
		if len(names) > 0 {
			help += " " + w.T("Peers: %s.", w.List(names...))
		}
		fields = append(fields, kit.Field{Key: "remote", Label: w.T("Members on peers"), Hint: w.T("peer/profile"),
			Value: strings.Join(remote, " "), Help: help})
	}
	about := w.T("A room seats %d to %d members. Each is a profile that answers in turn.", limits.GetLeastMembers(), limits.GetMostMembers())
	switch n := len(limits.GetProfiles()); {
	case n == 0:
		about += " " + w.T("No profile here may sit in a new room. The rooms settings choose the profiles a room seats.")
	case n < int(limits.GetLeastMembers()) && len(peers.Value.GetPeers()) == 0:
		about += " " + w.N(n, "Only %d profile here may sit in a room, so make another profile in Profiles first.",
			"Only %d profiles here may sit in a room, so make another profile in Profiles first.", n)
	}
	return kit.Form(kit.FormProps{Title: title, About: about, Fields: fields, Action: w.T("Create"), Close: p.close,
		Submit: func(_ context.Context, values map[string]string) error {
			members := make([]*roomsv1.Member, 0, len(fields))
			for _, profile := range limits.GetProfiles() {
				if values["seat:"+profile] == "true" {
					members = append(members, &roomsv1.Member{Profile: profile})
				}
			}
			for _, word := range strings.Fields(values["remote"]) {
				peer, there, _ := strings.Cut(word, "/")
				members = append(members, &roomsv1.Member{Peer: strings.TrimSpace(peer), PeerProfile: strings.TrimSpace(there)})
			}
			if err := roomsSeats(w, limits, len(members)); err != nil {
				return err
			}
			made, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*roomsv1.CreateResponse, error) {
				return roomsService(conn).Create(ctx, &roomsv1.CreateRequest{Name: strings.TrimSpace(values["name"]), Members: members})
			})
			if err == nil && p.made != nil {
				p.made(made.GetRoom().GetId())
			}
			return err
		}})
})

// roomsAboutProps are the inputs for the dialog about rooms on this icebath.
type roomsAboutProps struct {
	// close closes the dialog
	close func()
}

// roomsAbout shows this icebath's room limits, whether it runs member replies, how rooms on other icebaths reach this profile, and
// the peers sharing rooms.
var roomsAbout = m.Component(func(c *m.Ctx, p roomsAboutProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	win := m.UseWindowSize(c)
	caps := kit.UseLoad(c, roomsLimits, nil)
	peers := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*roomsv1.PeersResponse, error) {
		return roomsService(conn).Peers(ctx, &roomsv1.PeersRequest{})
	}, nil)
	title := w.T("Rooms on this icebath")
	if !caps.Ready {
		return roomsWaiting(th, win.W, title, caps.Problem, p.close)
	}
	v := caps.Value
	size := func(n int64) string { return w.Size(float64(n)) }
	handles := make([]string, 0, len(v.GetReservedHandles()))
	for _, reserved := range v.GetReservedHandles() {
		handles = append(handles, "@"+reserved)
	}
	routes := make([]string, 0, len(v.GetRouting()))
	for _, mode := range v.GetRouting() {
		routes = append(routes, roomsRouting(w, mode))
	}
	driver, tone := w.T("Yes, for every room hosted here."), core.ToneGood
	if !v.GetDriver() {
		driver, tone = w.T("No. The rooms service is not running, so member replies wait."), core.ToneWarn
	}
	link := v.GetLink()
	elsewhere, linked := "", core.ToneInfo
	if link.GetEnabled() {
		elsewhere = w.T("Rooms on other icebaths can seat %s at %s.", link.GetProfile(), link.GetUrl())
		if security := link.GetSecurity(); security != "" {
			elsewhere += " " + w.T("The link uses %s.", security)
		}
	} else {
		elsewhere = strings.TrimSpace(kit.OneLine(cmp.Or(link.GetReasonWords(), link.GetReason())) + " " + kit.OneLine(link.GetAdvice()))
		linked = core.ToneWarn
	}
	upload := ""
	if seconds := v.GetUploadSeconds(); seconds > 0 {
		upload = w.Span(time.Duration(seconds) * time.Second)
	}
	known := make([]string, 0, len(peers.Value.GetPeers()))
	for _, peer := range peers.Value.GetPeers() {
		line := strings.TrimSpace(peer.GetName() + "  " + peer.GetUrl())
		if profile := peer.GetProfile(); profile != "" {
			line += "  " + w.T("as %s", profile)
		}
		if !peer.GetKeyed() {
			line += "  " + w.T("without a stored key")
		}
		if note := kit.OneLine(peer.GetNote()); note != "" {
			line += "  " + note
		}
		known = append(known, line)
	}
	facts := []kit.Fact{
		{Name: w.T("Members"), Value: w.T("%d to %d in a room", v.GetLeastMembers(), v.GetMostMembers())},
		{Name: w.T("Rounds"), Value: w.T("%d after each message, then the discussion pauses", v.GetMaxRounds())},
		{Name: w.T("Replies"), Value: w.T("%d after each message, then the discussion pauses", v.GetMaxMessages())},
		{Name: w.T("Continuations"), Value: w.T("%d for each discussion", v.GetMaxContinues())},
		{Name: w.T("Message text"), Value: size(int64(v.GetTextBytes()))},
		{Name: w.T("A file"), Value: size(v.GetFileBytes())},
		{Name: w.T("Files on a message"), Value: w.T("%s, %s in all", w.Number(v.GetMessageFiles()), size(v.GetMessageBytes()))},
		{Name: w.T("Waiting uploads"), Value: w.T("%s, %s in all", w.Number(v.GetPendingFiles()), size(v.GetPendingBytes()))},
		{Name: w.T("Upload kept for"), Value: upload},
		{Name: w.T("Files in a room"), Value: w.T("%s, %s in all", w.Number(v.GetRoomFiles()), size(v.GetRoomBytes()))},
		{Name: w.T("Room names"), Value: w.N(int(v.GetNameChars()), "up to %d character", "up to %d characters", int(v.GetNameChars()))},
		{Name: w.T("File names"), Value: w.N(int(v.GetFileNameChars()), "up to %d character", "up to %d characters", int(v.GetFileNameChars()))},
		{Name: w.T("Handles"), Value: w.N(int(v.GetHandleChars()), "up to %d character", "up to %d characters", int(v.GetHandleChars()))},
		{Name: w.T("Handle shape"), Value: v.GetHandlePattern(), Code: true},
		{Name: w.T("Every member"), Value: w.List(handles...)},
		{Name: w.T("Who answers"), Value: w.List(routes...)},
		{Name: w.T("Profiles to seat"), Value: w.List(v.GetProfiles()...)},
		{Name: w.T("Members from peers"), Value: w.OnOff(v.GetPeers())},
		{Name: w.T("Replies run here"), Value: driver, Tone: tone},
		{Name: w.T("This profile elsewhere"), Value: elsewhere, Tone: linked},
		{Name: w.T("This icebath"), Value: v.GetAuthority(), Code: true},
	}
	acts := []kit.Action{}
	if !v.GetDriver() {
		acts = append(acts, kit.Action{Title: w.T("Services"), Main: true, Run: func() { nav.Open("services", "rooms") }})
	}
	acts = append(acts,
		kit.Action{Title: w.T("Settings"), Run: func() { nav.Setting("rooms") }},
		kit.Action{Title: w.T("Refresh"), Run: func() {
			caps.Reload()
			peers.Reload()
		}},
		kit.Action{Title: w.T("Close"), Run: p.close},
	)
	var peerPart m.Node
	if peers.Problem != "" {
		peerPart = kit.Part(th, w.T("Peers"), m.Text(peers.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	} else {
		peerPart = kit.Part(th, w.T("Peers"), kit.Items(th, core.ToneInfo, known...), kit.Quiet(th, roomsReach(w, peers.Value)))
	}
	return m.Dialog(m.DialogProps{Open: true, Title: title, Width: kit.DialogWidth(win.W, 100), OnClose: p.close, HideClose: true,
		Footer: kit.Buttons("rooms-about", acts...),
	}, m.ScrollView(m.ScrollViewProps{ID: "rooms-about", Focusable: true, AutoFocus: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, kit.Facts(facts), peerPart)))
})

// roomsReach says where peers reach this icebath, or that the address they need is not set.
func roomsReach(w *lang.Language, peers *roomsv1.PeersResponse) string {
	if peers == nil {
		return ""
	}
	if reach := peers.GetReachedAt(); reach != "" {
		return w.T("Peers reach this icebath at %s.", reach)
	}
	return w.T("Peers reach this icebath at the public address in the server settings, which is not set yet.")
}

// roomsEventProps are the inputs for the dialog that shows one feed row in full.
type roomsEventProps struct {
	// room is the room's ID
	room string
	// item is the row
	item roomsItem
	// act saves the files the row carries and copies its text
	act roomsAct
	// close closes the dialog
	close func()
}

// roomsEvent shows one feed row in full: who wrote it and when, what it says, the files it carried with a way to save each, and the
// tools used for it.
var roomsEvent = m.Component(func(c *m.Ctx, p roomsEventProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	win := m.UseWindowSize(c)
	it := p.item
	who := it.who
	if it.handle != "" {
		who += "  @" + it.handle
	}
	thread := ""
	if it.kind == roomsSaid {
		thread = cmp.Or(it.thread, w.T("main thread"))
	}
	when := ""
	if !it.at.IsZero() {
		when = w.When(it.at)
	}
	rows := []m.Node{kit.Facts([]kit.Fact{
		{Name: w.As("sender", "From"), Value: who},
		{Name: w.T("When"), Value: when},
		{Name: w.T("Thread"), Value: thread},
		{Name: w.T("For"), Value: it.to},
		{Name: w.T("Event"), Value: roomsAbove(w, it.event.GetSeq(), 0)},
		{Name: w.T("Kind"), Value: it.event.GetKind(), Code: true},
		{Name: w.T("Event ID"), Value: it.event.GetId(), Code: true},
	})}
	if text := strings.TrimSpace(it.text); text != "" {
		if it.markdown {
			rows = append(rows, m.Markdown(m.MarkdownProps{Content: text, SoftWrapCode: true, OnLinkClick: p.act.nav.Link, Style: m.NewStyle().WPct(100)}))
		} else {
			rows = append(rows, m.Text(kit.Clean(text), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord)))
		}
	}
	files := make([]m.Node, 0, len(it.files))
	for n, file := range it.files {
		files = append(files, m.Row(m.Props{Key: "file:" + strconv.Itoa(n), Style: m.NewStyle().WPct(100).GapAll(2).Align(m.AlignCenter)},
			m.Text(kit.OneLine(file.GetName()), kit.Line().FGColor(th.FG).Shrink(1).MinW(4)),
			m.Text(roomsFileNote(w, file), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			m.Button(m.ButtonProps{ID: "rooms-event-save-" + strconv.Itoa(n), Label: w.T("Save"), Variant: m.ButtonFlat, Compact: true,
				OnClick: func() { p.act.save(p.room, file) }}),
		))
	}
	rows = append(rows, kit.Part(th, w.T("Files"), files...), kit.Part(th, w.T("Tools"), kit.Quiet(th, it.tools)))
	acts := []kit.Action{}
	if strings.TrimSpace(it.text) != "" {
		acts = append(acts, kit.Action{Title: w.T("Copy"), Run: func() { p.act.copy(it.text) }})
	}
	acts = append(acts, kit.Action{Title: w.T("Close"), Main: true, Run: p.close})
	return m.Dialog(m.DialogProps{Open: true, Title: cmp.Or(it.who, w.T("In the room")), Width: kit.DialogWidth(win.W, 104), OnClose: p.close,
		HideClose: true, Footer: kit.Buttons("rooms-event", acts...),
	}, m.ScrollView(m.ScrollViewProps{ID: "rooms-event", Focusable: true, AutoFocus: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)))
})
