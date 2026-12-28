package rooms

import (
	"context"
	"fmt"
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

// sharingTab shows a room's copies. For a room hosted here it lists the peers, and for a copy it shows the copy's status.
var sharingTab = component.New(func(_ *state.Ctx, props *followed) element.Node {
	if props.room.GetReplica() {
		return copyTab(props.room)
	}
	return sharesTab(props.room)
})

// partner is a peer that has or could get a copy of the room.
type partner struct {
	name  string
	peer  *roomsv1.Peer  // Nil if the peer is no longer set up
	share *roomsv1.Share // Nil if the peer does not have a copy
}

// standing returns the sharing status for a peer and the matching tone.
func (p partner) standing() (string, style.Tone) {
	switch {
	case p.share.GetRemoving():
		return kit.T("Being removed"), style.Warning
	case p.share.GetError() != "":
		return kit.T("Sync failed"), style.Danger
	case p.share != nil && p.share.GetSynced() == nil:
		return kit.T("First sync"), style.Primary
	case p.share != nil:
		return kit.T("Shared"), style.Success
	case !p.peer.GetKeyed():
		return kit.T("No API key"), style.Neutral
	}
	return kit.T("Not shared"), style.Neutral
}

// partners returns the profile's peers with their copies of the room. Peers with a copy come first.
func partners(peers []*roomsv1.Peer, shares []*roomsv1.Share) []partner {
	byName := map[string]*roomsv1.Peer{}
	for _, p := range peers {
		byName[p.GetName()] = p
	}
	var out []partner
	for _, s := range shares {
		out = append(out, partner{name: s.GetPeer(), peer: byName[s.GetPeer()], share: s})
		delete(byName, s.GetPeer())
	}
	for _, p := range peers {
		if byName[p.GetName()] != nil {
			out = append(out, partner{name: p.GetName(), peer: p})
		}
	}
	return out
}

// sharesTab lists the peers for a room that is hosted here, with actions to share the room.
var sharesTab = component.New(func(c *state.Ctx, r *roomsv1.Room) element.Node {
	env := kit.Use(c)
	var shared strings.Builder
	for _, s := range r.GetShares() {
		fmt.Fprintf(&shared, "%s %t;", s.GetPeer(), s.GetRemoving())
	}
	read := kit.UseQuery(c, func(ctx context.Context) (*roomsv1.PeersResponse, error) {
		return service(env).Peers(ctx, &roomsv1.PeersRequest{Room: r.GetId()})
	}, r.GetId(), shared.String())
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("A peer with access to the room keeps a copy, and its users can read the room and write in it."),
		Actions: []kit.Action{
			{Label: kit.T("Set up peers"), Key: "p", Do: func() { env.Open("peers", "") }},
			handOverAction(env, r),
			{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
		},
	}, kit.Load(read, func(p *roomsv1.PeersResponse) element.Node {
		return column(
			kit.Facts(
				kit.Fact{Label: kit.T("Host"), Value: kit.T("%s, epoch %d", hostName(r), r.GetEpoch()), Hint: r.GetAuthority()},
				kit.Fact{Label: kit.T("Address for peers"), Value: kit.Or(p.GetReachedAt(), kit.T("No address is set."))},
			),
			focused(kit.Table(kit.TableProps[partner]{
				Label: kit.T("Peers"), Items: partners(p.GetPeers(), r.GetShares()), Key: func(p partner) string { return p.name + "/" + p.share.GetProfile() },
				Empty: kit.T("This profile has no peers. Set one up to share the room with it."),
				Columns: []kit.Column[partner]{
					{Title: kit.T("Peer"), Width: style.Fr(1), Text: func(p partner) string { return p.name }},
					{Title: kit.T("Address"), Width: style.Fr(2), Quiet: true, Text: func(p partner) string { return p.peer.GetUrl() }},
					{Title: kit.T("Status"), Width: 14, Text: func(p partner) string { said, _ := p.standing(); return said },
						Tone: func(p partner) style.Tone { _, tone := p.standing(); return tone }},
					{Title: kit.T("Sent"), Width: 12, Align: style.End, Text: func(p partner) string {
						if p.share == nil {
							return ""
						}
						return kit.T("%d of %d", p.share.GetPushed(), r.GetLatest())
					}},
					{Title: kit.T("Synced"), Width: 14, Quiet: true, Text: func(p partner) string { return short(p.share.GetSynced()) }},
				},
				OnOpen: func(p partner) {
					said, tone := p.standing()
					env.Show(p.name, kit.Facts(
						kit.Fact{Label: kit.T("Status"), Value: said, Tone: tone},
						kit.Fact{Label: kit.T("Problem"), Value: p.share.GetError(), Tone: style.Danger},
						kit.Fact{Label: kit.T("Address"), Value: p.peer.GetUrl()},
						kit.Fact{Label: kit.T("Profile there"), Value: p.peer.GetProfile()},
						kit.Fact{Label: kit.T("Note"), Value: p.peer.GetNote()},
						kit.Fact{Label: kit.T("Shared by"), Value: p.share.GetProfile()},
						kit.Fact{Label: kit.T("Synced"), Value: when(p.share.GetSynced())},
					))
				},
				Actions: func(p partner) []kit.Action { return partnerActions(env, r, p) },
			})))
	}))
})

// partnerActions returns the sharing actions for a peer.
func partnerActions(env *kit.Env, r *roomsv1.Room, p partner) []kit.Action {
	if p.share == nil {
		return []kit.Action{{
			Label: kit.T("Share the room"), Key: "s", Primary: true, Disabled: !r.GetHere() || !live(r) || !p.peer.GetKeyed(),
			Confirm: kit.T("Share %s with %s? Its users can read the whole log and write in the room.", r.GetName(), p.name),
			Run: func(ctx context.Context) error {
				_, err := service(env).Share(ctx, &roomsv1.ShareRequest{Room: r.GetId(), Peer: p.name})
				if err == nil {
					env.Done(kit.T("The room is shared with %s", p.name))
				}
				return err
			},
		}}
	}
	return []kit.Action{{
		Label: kit.T("Stop sharing"), Key: "d", Tone: style.Danger, Disabled: p.share.GetRemoving(),
		Confirm: kit.T("Stop sharing %s with %s? Its copy is removed at the next sync.", r.GetName(), p.name),
		Run: func(ctx context.Context) error {
			_, err := service(env).Unshare(ctx, &roomsv1.UnshareRequest{Room: r.GetId(), Peer: p.name, RequestId: uuid.NewString()})
			if err == nil {
				env.Done(kit.T("%s's copy will be removed at the next sync", p.name))
			}
			return err
		},
	}}
}

// handOverAction gives up a room to an icebath that has taken it over.
func handOverAction(env *kit.Env, r *roomsv1.Room) kit.Action {
	return kit.Action{Label: kit.T("Hand the room over"), Key: "o", Tone: style.Danger, Disabled: !r.GetHere() || !live(r), Do: func() {
		env.Ask(kit.T("Hand the room over"), kit.FormProps{
			Message: &roomsv1.DemoteRequest{Room: r.GetId(), Epoch: r.GetEpoch() + 1}, Only: []string{"authority", "epoch"},
			Yes: kit.T("Hand it over"), Tone: style.Danger,
			Labels: map[string]string{"authority": kit.T("Installation"), "epoch": kit.T("Epoch")},
			Hints: map[string]string{
				"authority": kit.T("The other icebath's ID. It took over the room while this icebath was unreachable, and you can find its ID in its rooms view under Limits. After this, nothing more can be written to the room here."),
				"epoch":     kit.T("The other icebath's epoch for the room. You can find it there in the room's Sharing tab."),
			},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				_, err := service(env).Demote(ctx, m.(*roomsv1.DemoteRequest))
				if err == nil {
					env.Done(kit.T("The other icebath is the room's host"))
				}
				return err
			},
		})
	}}
}

// copyTab shows a copy's status and the changes that are not sent to its host yet.
var copyTab = component.New(func(c *state.Ctx, r *roomsv1.Room) element.Node {
	env := kit.Use(c)
	read := kit.UseQuery(c, func(ctx context.Context) (*roomsv1.ReplicaStateResponse, error) {
		return service(env).ReplicaState(ctx, &roomsv1.ReplicaStateRequest{Room: r.GetId()})
	}, r.GetId(), r.GetSynced().GetSeconds(), r.GetQueued(), r.GetLatest())
	known := castOf(r.GetMembers(), nil)
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("This is a copy. The host runs the replies, and your changes here are sent to the host."),
		Actions: []kit.Action{
			promoteAction(env, r),
			{Label: kit.T("Host's work"), Key: "h", Disabled: !read.Loaded, Do: func() {
				env.Show(kit.T("Host's work"), report(read.Value.GetWork(), known))
			}},
			{Label: kit.T("Reload"), Key: "l", Do: read.Reload},
		},
	}, kit.Load(read, func(s *roomsv1.ReplicaStateResponse) element.Node {
		return column(
			kit.Facts(
				kit.Fact{Label: kit.T("Host"), Value: kit.Or(s.GetHome(), s.GetAuthority()), Hint: s.GetAuthority()},
				kit.Fact{Label: kit.T("Address"), Value: kit.Or(s.GetUrl(), kit.T("The host has not shared its address."))},
				kit.Fact{Label: kit.T("Epoch"), Value: kit.Number(s.GetRoom().GetEpoch())},
				kit.Fact{Label: kit.T("Shared with"), Value: s.GetThrough()},
				kit.Fact{Label: kit.T("Events here"), Value: kit.T("%d of %d", s.GetKept(), s.GetKnown())},
				kit.Fact{Label: kit.T("Last sync"), Value: kit.Or(when(s.GetSynced()), kit.T("Never"))},
			),
			kit.Table(kit.TableProps[*roomsv1.Queued]{
				Label: kit.T("Changes for the host"), Items: s.GetQueued(), Key: (*roomsv1.Queued).GetId, NoSort: true,
				Empty: kit.T("The host has received every change made here."),
				Columns: []kit.Column[*roomsv1.Queued]{
					{Title: kit.T("Change"), Width: style.Fr(1), Text: func(q *roomsv1.Queued) string { return kit.Or(q.GetOpWords(), kit.Humanize(q.GetOp())) }},
					{Title: kit.T("Made"), Width: 14, Quiet: true, Text: func(q *roomsv1.Queued) string { return short(q.GetQueued()) }},
					{Title: kit.T("Host's answer"), Width: style.Fr(2), Text: func(q *roomsv1.Queued) string { return kit.Or(q.GetError(), kit.T("Waiting to be sent.")) },
						Tone: func(q *roomsv1.Queued) style.Tone {
							if q.GetError() != "" {
								return style.Danger
							}
							return style.Neutral
						}},
				},
				OnOpen: func(q *roomsv1.Queued) { env.Show(kit.Or(q.GetOpWords(), kit.Humanize(q.GetOp())), kit.DetailOf(q)) },
			}))
	}))
})

// promoteAction makes this icebath the host of a room, starting from its copy.
func promoteAction(env *kit.Env, r *roomsv1.Room) kit.Action {
	return kit.Action{Label: kit.T("Host it here"), Key: "p", Tone: style.Warning, Disabled: !live(r), Do: func() {
		env.Prompt(kit.Prompt{
			Title: kit.T("Host %s here", r.GetName()), Label: kit.T("Reason"), Optional: true, Yes: kit.T("Host it here"),
			Hint: kit.T("This icebath takes over the room from %s. Do this only if the old host is gone for good. If it is still running, both icebaths host their own version of the room until you hand one over. The reason is saved in the log.", hostName(r)),
			Submit: func(ctx context.Context, reason string) error {
				answer, err := service(env).Promote(ctx, &roomsv1.PromoteRequest{Room: r.GetId(), Reason: reason, RequestId: uuid.NewString()})
				if err != nil {
					return err
				}
				n := answer.GetApplied()
				env.Notify(style.Success, kit.T("This icebath hosts the room"), kit.N(n, "%d pending change was made.", "%d pending changes were made.", n))
				if failed := answer.GetFailed(); len(failed) > 0 {
					lines := []element.Node{kit.Quiet(kit.T("These changes were waiting for the old host and could not be made here."))}
					for _, said := range failed {
						lines = append(lines, component.Text(said))
					}
					env.Show(kit.T("Lost changes"), component.Col(component.Props{}, lines...))
				}
				return nil
			},
		})
	}}
}
