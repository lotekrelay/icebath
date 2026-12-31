package shell

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// recentMost is how many chats the rail and the palette list.
const recentMost = 12

// recent is a hook that lists the newest chats of the profile.
func recent(c *state.Ctx) link.Data[[]*sessionsv1.Session] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Session, error) {
		listed, err := sessionsv1connect.NewSessionServiceClient(conn).List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Limit: recentMost}})
		return listed.GetSessions(), err
	}).On(c, link.TopicSessions)
}

// called returns the name of a chat.
func called(s *sessionsv1.Session) string {
	return cmp.Or(s.GetTitle(), s.GetPreview(), "Untitled chat")
}

// row is a row of the rail: a place, a page or a chat.
type row struct {
	key   string
	place *Place
	page  *Page
	chat  *sessionsv1.Session
	below []row
	title string
}

const chatsKey = "chats"

func rows(r *Registry, chats []*sessionsv1.Session) []row {
	var all []row
	for i := range r.places {
		place := &r.places[i]
		at := row{key: "place:" + place.ID, place: place, title: place.Title}
		for j := range place.Pages {
			at.below = append(at.below, row{key: "page:" + place.Pages[j].ID, page: &place.Pages[j], title: place.Pages[j].Title})
		}
		all = append(all, at)
	}
	if r.console != nil && len(chats) > 0 {
		at := row{key: chatsKey, title: "Recent chats"}
		for _, chat := range chats {
			at.below = append(at.below, row{key: "chat:" + chat.GetId(), chat: chat, title: called(chat)})
		}
		all = append(all, at)
	}
	return all
}

type railProps struct {
	w     *window
	ref   *state.RefObject[component.ListHandle]
	first bool // It takes the focus as it mounts.
}

// rail is the tree of places, their pages and the recent chats.
var rail = component.New(func(c *state.Ctx, p railProps) element.Node {
	nav := Nav{p.w}
	t := state.Use(c, app.Theme)
	here := state.Use(c, p.w.history).at().page
	chats, _ := recent(c).Value()
	placed := p.w.registry.of[here.ID]
	selected, choose := state.UseState(c, "page:"+here.ID)
	open := state.UseBinding(c, state.Default([]string{"place:" + placed.ID, chatsKey}))
	state.UseEffect(c, func() state.Cleanup {
		choose("page:" + here.ID)
		open.Update(func(keys []string) []string {
			if slices.Contains(keys, "place:"+placed.ID) {
				return keys
			}
			return append(slices.Clone(keys), "place:"+placed.ID)
		})
		return nil
	}, state.On(here.ID))

	tree := component.TreeProps[row]{
		Label: "Places", AutoFocus: p.first, Items: rows(p.w.registry, chats),
		ItemKey: func(r row) string { return r.key }, ItemText: func(r row) string { return r.title },
		Children: func(r row) []row { return r.below }, Expanded: open, Selected: state.Bind(selected, choose), ScrollMargin: 1,
		OnActivate: func(e component.Entry[row]) {
			switch r := e.Item; {
			case r.place != nil:
				nav.Go(r.place.Pages[0].ID)
			case r.page != nil:
				nav.Go(r.page.ID)
			case r.chat != nil:
				nav.Chat(r.chat.GetProfile(), r.chat.GetId())
			}
		},
		OnKeyDown: func(ev *event.KeyEvent) {
			for _, place := range p.w.registry.places {
				if place.Letter != "" && ev.Matches(place.Letter) {
					ev.PreventDefault()
					ev.StopPropagation()
					nav.Go(place.Pages[0].ID)
				}
			}
		},
		Render: func(e component.Entry[row]) element.Node {
			look := style.Style{TextWrap: style.WrapTruncate, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, FG: t.FGSecondary}
			var end element.Node
			switch r := e.Item; {
			case r.place != nil:
				look.Ink = style.Ink{FG: t.FG, Attrs: style.Bold}
				if !e.State.Has(style.Expanded) {
					end = counted(countProps{r.place.Pages}).Key(r.key)
				}
			case r.page != nil:
				if r.page == here {
					look.Ink = style.Ink{FG: t.Primary, Attrs: style.Bold}
				}
				if r.page.Count != nil {
					end = counted(countProps{[]Page{*r.page}}).Key(r.key)
				}
			}
			var letter element.Node
			if e.Item.place != nil {
				letter = ui.Quiet(e.Item.place.Letter, style.Style{FlexShrink: style.Off})
			}
			return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, component.Text(e.Item.title, look), end, letter)
		},
	}
	tree.Style = ui.Fill
	if p.ref != nil {
		tree.Ref = p.ref
	}
	return component.Tree(tree)
})

type countProps struct{ pages []Page }

// counted adds up the live numbers of pages. The pages of a row never change, so their hooks always run in the same order.
var counted = component.New(func(c *state.Ctx, p countProps) element.Node {
	t := state.Use(c, app.Theme)
	var sum Count
	for _, page := range p.pages {
		if page.Count != nil {
			n := page.Count(c)
			sum.N += n.N
			sum.Urgent = sum.Urgent || n.Urgent
		}
	}
	if sum.N == 0 {
		return nil
	}
	ink := t.FGSecondary
	if sum.Urgent {
		ink = t.Warning
	}
	return component.Text(strconv.Itoa(sum.N), style.Style{FG: ink, FlexShrink: style.Off})
})

// drawer shows the rail over a page that leaves it no room.
var drawer = component.New(func(c *state.Ctx, w *window) element.Node {
	open := state.Use(c, w.open).rail
	return ui.Dialog(component.DialogProps{Label: "Places", Side: style.Left, Width: railWidth + 4, NoClose: true,
		Open: state.Bind(open, func(on bool) { w.open.Set(overlays{rail: on}) })}, rail(railProps{w: w, first: true}))
})
