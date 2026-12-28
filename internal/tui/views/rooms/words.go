package rooms

import (
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// clock converts a server time. It returns the zero time if at is nil.
func clock(at *timestamppb.Timestamp) time.Time {
	if at == nil {
		return time.Time{}
	}
	return at.AsTime()
}

// when formats a time with its date. It returns an empty string if at is nil.
func when(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.When(at.AsTime().Local())
}

// short formats a time for a table column. It returns an empty string if at is nil.
func short(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.Short(at.AsTime())
}

// count formats a number for a tab's badge. It returns an empty string for zero, which hides the badge.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// list joins texts into a list for use in a sentence.
func list(all []string) string {
	return kit.Language().List(all...)
}

// memberName returns a member's display name.
func memberName(m *roomsv1.Member) string {
	return kit.Or(m.GetName(), m.GetHandle(), m.GetId())
}

// memberNames returns the members' display names.
func memberNames(members []*roomsv1.Member) []string {
	names := make([]string, len(members))
	for i, m := range members {
		names[i] = memberName(m)
	}
	return names
}

// memberHome returns the profile behind a member, on this icebath or on a peer.
func memberHome(m *roomsv1.Member) string {
	switch {
	case m.GetPeer() == "" && m.GetInstallation() == "":
		return m.GetProfile()
	case m.GetPeerProfile() == "":
		return kit.T("%s's default profile", kit.Or(m.GetPeer(), m.GetInstallation()))
	}
	return kit.T("%s on %s", m.GetPeerProfile(), kit.Or(m.GetPeer(), m.GetInstallation()))
}

// linkWords describes the connection to a member's icebath and returns the matching tone.
func linkWords(m *roomsv1.Member) (string, style.Tone) {
	switch m.GetLink() {
	case "":
		return kit.T("Here"), style.Success
	case "ready":
		return kit.T("Reachable"), style.Success
	case "unavailable":
		return kit.T("Not reachable"), style.Danger
	case "reauthorize":
		return kit.T("Add it again"), style.Warning
	}
	return kit.Humanize(m.GetLink()), style.Neutral
}

// standing returns a room's status and the matching tone.
func standing(r *roomsv1.Room) (string, style.Tone) {
	s := r.GetStatus()
	switch {
	case r.GetDisbanded() != nil:
		return kit.T("Disbanded"), style.Neutral
	case s.GetStalled():
		return kit.T("Stalled"), style.Danger
	case s.GetWaiting() > 0:
		return kit.N(s.GetWaiting(), "%d waits for you", "%d wait for you", s.GetWaiting()), style.Warning
	case s.GetBlocked():
		return kit.T("Blocked"), style.Warning
	case s.GetWorking():
		return kit.T("Working"), style.Primary
	case !r.GetHere() && !r.GetReplica():
		return kit.T("Hosted elsewhere"), style.Neutral
	}
	return kit.T("Idle"), style.Success
}

// taskWords returns a reply's status and the matching tone.
func taskWords(status string) (string, style.Tone) {
	switch status {
	case "queued":
		return kit.T("Next"), style.Neutral
	case "running":
		return kit.T("Replying"), style.Primary
	case "stopping":
		return kit.T("Stopping"), style.Warning
	case "indeterminate":
		return kit.T("Unknown"), style.Warning
	case "deferred":
		return kit.T("Postponed"), style.Warning
	case "stalled":
		return kit.T("Stalled"), style.Danger
	case "settled":
		return kit.T("Finished"), style.Success
	case "failed":
		return kit.T("Failed"), style.Danger
	case "cancelled":
		return kit.T("Stopped"), style.Warning
	}
	return kit.Humanize(status), style.Neutral
}

// routingWords describes who answers a message that does not mention anyone.
func routingWords(routing string) string {
	switch routing {
	case "", "everyone":
		return kit.T("Every member")
	case "lead":
		return kit.T("Members picked by the lead")
	case "auto":
		return kit.T("Members picked by icebath")
	}
	return kit.Humanize(routing)
}

// live reports whether users can still write in the room from here.
func live(r *roomsv1.Room) bool {
	return r.GetDisbanded() == nil && (r.GetHere() || r.GetReplica())
}

// seconds formats a number of seconds as a duration.
func seconds(n int32) string {
	return kit.Span(time.Duration(n) * time.Second)
}

// column stacks children vertically in the remaining space.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// scroll stacks children vertically in the remaining space, and scrolls if they do not fit.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// landing records whether a page's content has received the focus.
type landing struct{ done bool }

// landings provides the enclosing page's landing.
var landings = state.NewContext(&landing{done: true})

// landed gives its children a new landing, so that the first list among them gets the focus.
var landed = component.View(func(c *state.Ctx) element.Node {
	page := state.UseMemo(c, func() *landing { return &landing{} }, state.OnMount)
	return element.Provide(landings, page, element.Children(c)...)
})

// focused moves the focus to its children, once per page. When the user moves through the tabs afterwards, the focus stays on the tabs.
var focused = component.View(func(c *state.Ctx) element.Node {
	inside := state.UseRef(c, element.FragmentHandle{})
	page := state.Use(c, landings)
	state.UseEffect(c, func() state.Cleanup {
		if !page.done {
			page.done = true
			inside.Current.Focus()
		}
		return nil
	}, state.OnMount)
	return element.FragmentWithRef(inside, element.Children(c)...)
})

// told confirms a change with a toast. A copy sends its changes to the room's host, which can take a while.
func told(env *kit.Env, r *roomsv1.Room, done string) {
	if r.GetReplica() {
		env.Notify(style.Secondary, kit.T("Sent to the host"), kit.T("%s makes the change the next time it is reachable.", kit.Or(r.GetHome(), kit.T("The host"))))
		return
	}
	env.Done(done)
}

// cast maps member IDs to a room's members, including former members.
type cast map[string]*roomsv1.Member

// castOf returns the room's members, including former members found in the events.
func castOf(members []*roomsv1.Member, events []*roomsv1.Event) cast {
	known := cast{}
	for _, e := range events {
		for _, m := range slices.Concat(e.GetMembership().GetPrevious(), e.GetMembership().GetMembers()) {
			known[m.GetId()] = m
		}
	}
	for _, m := range members {
		known[m.GetId()] = m
	}
	return known
}

// name returns the display name for a member ID.
func (k cast) name(id string) string {
	if m := k[id]; m != nil {
		return memberName(m)
	}
	return id
}

// names returns the display names for member IDs.
func (k cast) names(ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = k.name(id)
	}
	return out
}

// sentence returns a server text with a period at its end.
func sentence(said string) string {
	said = strings.TrimSpace(said)
	if said == "" || strings.ContainsRune(".!?", rune(said[len(said)-1])) {
		return said
	}
	return said + "."
}
