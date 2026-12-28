package rooms

import (
	"context"
	"sync/atomic"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

const (
	newestEvents  = 200 // Number of events loaded when a room opens
	earlierEvents = 200 // Number of events loaded at a time when scrolling back
)

// followed is a room's current state.
type followed struct {
	room     *roomsv1.Room
	settings *roomsv1.ContextSet
	events   []*roomsv1.Event
	uploads  []*roomsv1.Upload
	gone     bool   // Reports that the room can no longer be read here
	why      string // Reason for gone
	earlier  func(ctx context.Context) error
}

// first returns the first loaded event's number, or 0 if there are no events.
func (f *followed) first() int64 {
	if len(f.events) == 0 {
		return 0
	}
	return f.events[0].GetSeq()
}

// useRoom follows a room, starting with its newest events.
func useRoom(c *state.Ctx, id string, tail int) kit.Query[*followed] {
	env := kit.Use(c)
	if tail == 0 {
		tail = newestEvents
	}
	// When a page returns to the top, it follows the room again and loads the same number of events.
	had := state.UseMemo(c, func() *atomic.Int64 { return new(atomic.Int64) }, state.On(id, tail))
	return kit.UseStream(c, func(ctx context.Context, emit func(*followed)) error {
		tail := max(tail, int(had.Load()))
		pokes, poke := poked()
		f := env.Client.FollowRoom(ctx, &roomsv1.FollowRequest{Room: id, Tail: int32(tail), Disbanded: true},
			func(icebath.RoomChange) { poke() }, icebath.FollowOptions{})
		tell := func() {
			if f.State() == nil {
				return
			}
			gone, why := f.Gone()
			had.Store(int64(len(f.Events())))
			emit(&followed{
				room: f.State().GetRoom(), settings: f.State().GetSettings(), events: f.Events(), uploads: f.Uploads().GetUploads(),
				gone: gone, why: why,
				earlier: func(ctx context.Context) error {
					_, err := f.Earlier(ctx, earlierEvents)
					poke()
					return err
				},
			})
		}
		for {
			select {
			case <-pokes:
				tell()
			case <-f.Done():
				if ctx.Err() != nil {
					return nil
				}
				tell()
				return f.Err()
			}
		}
	}, id, tail)
}

// roomProps are the props of roomPage.
type roomProps struct {
	id   string
	tab  string     // First tab to show
	tail int        // Number of newest events to load at first, where 0 means the default
	back kit.Action // Returns to the room list. It is set when the page replaces the list instead of opening on top of it.
}

// roomPage shows a room and stays current while it is open.
var roomPage = component.New(func(c *state.Ctx, props roomProps) element.Node {
	read := useRoom(c, props.id, props.tail)
	return kit.Load(read, func(f *followed) element.Node {
		return landed(roomView(roomViewProps{followed: f, tab: props.tab, back: props.back}))
	})
})

// roomViewProps are the props of roomView.
type roomViewProps struct {
	*followed
	tab  string     // First tab to show
	back kit.Action // Returns to the room list. Optional.
}

// roomView shows a room's status and its tabs. The user's unsent message is kept while they look at other tabs.
var roomView = component.New(func(c *state.Ctx, props roomViewProps) element.Node {
	env := kit.Use(c)
	r := props.room
	tab, show := state.UseState(c, kit.Or(props.tab, tabTalk))
	written := state.UseBinding(c, state.Default(draft{}))
	steps := state.UseBinding(c, state.Default(false))
	selected := state.UseBinding(c, state.Default(""))

	pause := r.GetStatus().GetPause()
	resume := kit.Action{
		Label: kit.T("Continue"), Key: "c", Primary: true, Hidden: !live(r) || !pause.GetPaused() || pause.GetGrants() >= pause.GetMost(),
		Run: func(ctx context.Context) error {
			_, err := service(env).Continue(ctx, &roomsv1.ContinueRequest{
				Room: r.GetId(), Discussion: pause.GetDiscussion(), RequestId: uuid.NewString(),
			})
			if err == nil {
				told(env, r, kit.T("The discussion continues"))
			}
			return err
		},
	}
	stop := stopAction(env, r)
	stop.Hidden = stop.Disabled || !r.GetStatus().GetWorking() && !r.GetStatus().GetBlocked()
	back := props.back
	back.Hidden = back.Do == nil
	kit.UseActions(c, kit.T("This room"), resume, stop, back)

	var gone element.Node
	if props.gone {
		gone = kit.Banner(style.Danger, kit.Or(props.why, kit.T("This room can no longer be read here.")))
	}
	said, tone := standing(r)
	about := list(memberNames(r.GetMembers()))
	if r.GetReplica() {
		about = kit.T("%s, a copy of the room hosted at %s", about, hostName(r))
	}
	panels := []component.Panel{
		{Item: component.Item{ID: tabTalk, Label: kit.T("Conversation")}, Content: talkTab(talkProps{
			followed: props.followed, draft: written, steps: steps, selected: selected, show: show,
		})},
		{Item: component.Item{ID: tabMembers, Label: kit.T("Members"), Badge: count(len(r.GetMembers()))}, Content: membersTab(membersProps{
			room: r, mention: func(handle string) {
				written.Update(func(d draft) draft { d.Text += "@" + handle + " "; d.ID = ""; return d })
				show(tabTalk)
			},
		})},
		{Item: component.Item{ID: tabFiles, Label: kit.T("Files"), Badge: count(len(props.uploads))}, Content: filesTab(filesProps{
			followed: props.followed, draft: written,
		})},
		{Item: component.Item{ID: tabWork, Label: kit.T("Work"), Badge: count(len(waitingFor(r)))}, Content: workTab(props.followed)},
		{Item: component.Item{ID: tabSettings, Label: kit.T("Settings")}, Content: settingsTab(props.followed)},
		{Item: component.Item{ID: tabSharing, Label: kit.T("Sharing"), Badge: count(len(r.GetShares()))}, Content: sharingTab(props.followed)},
	}
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Padding: style.XY(1, 0)})},
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
			component.Box(component.Props{FlexShrink: style.Off}, kit.Strong(r.GetName())),
			kit.Badge(said, tone),
			component.Text(about, style.Merge(kit.Fill, style.Style{TextWrap: style.WrapTruncate})),
			kit.Buttons(resume, stop, back)),
		gone,
		component.Tabs(component.TabsProps{
			Props: component.Props{Style: kit.Fill}, Panels: panels, Selected: state.Bind(tab, show),
		}),
	)
})
