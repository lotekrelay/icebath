// Package rooms is the view for rooms, where several profiles and people talk together. It has the room list, the page for creating a
// room, and a page for each room with its conversation, members, files, work, settings and sharing.
package rooms

import (
	"context"
	"slices"
	"strconv"
	"strings"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	return []kit.View{{
		ID: "rooms", Title: kit.T("Rooms"), Group: kit.T("Chat apps"),
		About:    kit.T("Several agents and people in one conversation"),
		Keywords: []string{"room", "group", "members", "discussion", "multi-agent", "share"},
		Render:   func(arg string) element.Node { return root(arg) },
	}}
}

// place is the user's location in the view: a tab or a page.
type place struct {
	Page string // One of the page constants below
	Tab  string // First tab to show, in the view or on a room's page
	Ref  string // Room ID or name with any words after it, or the name and members for a new room
	All  bool   // Includes disbanded rooms
	Nth  int    // Page to show in the paged room list, counted from 1
}

// The view's pages.
const (
	pageTabs  = ""
	pageRoom  = "room"
	pageNew   = "new"
	pagePaged = "paged"
)

// The tabs in the view and on a room's page.
const (
	tabRooms    = "rooms"
	tabPeers    = "peers"
	tabLimits   = "limits"
	tabTalk     = "talk"
	tabMembers  = "members"
	tabFiles    = "files"
	tabWork     = "work"
	tabSettings = "settings"
	tabSharing  = "sharing"
)

// parse reads the /rooms command's argument: a verb with its own arguments, or a room's ID or name.
func parse(arg string) place {
	arg = strings.TrimSpace(arg)
	verb, rest, _ := strings.Cut(arg, " ")
	rest = strings.TrimSpace(rest)
	room := func(tab string) place {
		if rest == "" {
			return place{Tab: tabRooms}
		}
		return place{Page: pageRoom, Tab: tab, Ref: rest}
	}
	switch strings.ToLower(verb) {
	case "", "help":
		return place{Tab: tabRooms}
	case "list", "ls", "--all":
		at := place{Tab: tabRooms}
		for _, word := range strings.Fields(arg) {
			if word == "--all" {
				at.All = true
			}
			if n, err := strconv.Atoi(word); err == nil && n > 1 {
				at.Page, at.Nth = pagePaged, n
			}
		}
		return at
	case "limits", "capabilities":
		return place{Tab: tabLimits}
	case "new", "create":
		return place{Page: pageNew, Ref: rest}
	case "peers":
		if rest == "" {
			return place{Tab: tabPeers}
		}
		return room(tabSharing)
	case "show", "log", "send", "stop", "continue":
		return room(tabTalk)
	case "files", "uploads", "withdraw":
		return room(tabFiles)
	case "retry", "discard", "approve", "deny", "work":
		return room(tabWork)
	case "rename", "settings", "context", "disband":
		return room(tabSettings)
	case "members":
		return room(tabMembers)
	case "share", "unshare", "replica", "promote", "demote":
		return room(tabSharing)
	}
	return place{Page: pageRoom, Tab: tabTalk, Ref: arg}
}

// words splits a text at its spaces, except for spaces inside quotes.
func words(text string) []string {
	var out []string
	var word strings.Builder
	var quote rune
	open := false
	end := func() {
		if open {
			out = append(out, word.String())
		}
		word.Reset()
		open = false
	}
	for _, r := range text {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case (r == '"' || r == '\'') && !open:
			quote, open = r, true
		case r == ' ' || r == '\t' || r == '\n':
			end()
		default:
			word.WriteRune(r)
			open = true
		}
	}
	end()
	return out
}

// named matches the start of said against the room IDs and names. It returns the matching room and the remaining words. A name may have
// spaces. A live room takes priority over a disbanded room with the same name. A name shared by several rooms does not match any of
// them.
func named(rooms []*roomsv1.Room, said []string) (*roomsv1.Room, []string) {
	for n := len(said); n > 0; n-- {
		ref := strings.Join(said[:n], " ")
		var live, past []*roomsv1.Room
		for _, r := range rooms {
			switch {
			case r.GetId() == ref:
				return r, said[n:]
			case !strings.EqualFold(r.GetName(), ref):
			case r.GetDisbanded() == nil:
				live = append(live, r)
			default:
				past = append(past, r)
			}
		}
		if len(live) == 0 {
			live = past
		}
		if len(live) == 1 {
			return live[0], said[n:]
		}
	}
	return nil, nil
}

// found is the result of looking up a room.
type found struct {
	id      string
	tail    int    // Number of newest events to load at first, where 0 means the default
	missing string // Message to show when the lookup fails
}

// find looks up a room by the ID or name at the start of ref.
func find(ctx context.Context, env *kit.Env, ref string) (*found, error) {
	var all []*roomsv1.Room
	for {
		page, err := service(env).List(ctx, &roomsv1.ListRequest{Disbanded: true, Offset: int32(len(all))})
		if err != nil {
			return nil, err
		}
		all = append(all, page.GetRooms()...)
		if !page.GetMore() || len(page.GetRooms()) == 0 {
			break
		}
	}
	if room, rest := named(all, words(ref)); room != nil {
		tail := 0
		if len(rest) == 1 {
			tail, _ = strconv.Atoi(rest[0])
		}
		return &found{id: room.GetId(), tail: max(tail, 0)}, nil
	}
	if slices.ContainsFunc(all, func(r *roomsv1.Room) bool { return strings.EqualFold(r.GetName(), strings.Join(words(ref), " ")) }) {
		return &found{missing: kit.T("Several rooms are named \"%s\". Pick a room from the list.", ref)}, nil
	}
	return &found{missing: kit.T("No room has the ID or name \"%s\".", ref)}, nil
}

// service returns a client for the server's rooms service.
func service(env *kit.Env) roomsv1connect.RoomsServiceClient {
	return roomsv1connect.NewRoomsServiceClient(env.Conn())
}

// root is the view. It shows the tabs or the page requested by its argument.
var root = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	at, goTo := state.UseState(c, parse(arg))
	all, setAll := state.UseState(c, at.All)
	asked := kit.UseQuery(c, func(ctx context.Context) (*found, error) {
		switch at.Page {
		case pageRoom:
			return find(ctx, env, at.Ref)
		case pageNew:
			// The command creates the room before it opens the view, unless the command failed.
			if said := words(at.Ref); len(said) > 2 {
				if room, err := find(ctx, env, `"`+said[0]+`"`); err == nil && room.id != "" {
					return room, nil
				}
			}
		}
		return &found{}, nil
	}, at.Page, at.Ref)

	home := func() { goTo(place{Tab: tabRooms}) }
	back := kit.Action{Label: kit.T("All rooms"), Key: "b", Do: home}
	switch at.Page {
	case pagePaged:
		return paged(pagedProps{nth: at.Nth, all: all, back: back})
	case pageRoom, pageNew:
		if asked.Loaded && asked.Value.id != "" {
			return roomPage(roomProps{id: asked.Value.id, tab: at.Tab, tail: asked.Value.tail, back: back})
		}
		return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true}, kit.Load(asked, func(room *found) element.Node {
			if at.Page != pageNew {
				return kit.Empty(room.missing)
			}
			return newRoom(newRoomProps{start: at.Ref, cancel: home, done: func(id string) {
				goTo(place{Page: pageRoom, Tab: tabTalk, Ref: id})
			}})
		}))
	}
	return landed(kit.Body(kit.BodyProps{}, kit.Tabs(at.Tab,
		kit.Tab{ID: tabRooms, Label: kit.T("Rooms"), Content: roomsTab(roomsProps{all: all, setAll: setAll})},
		kit.Tab{ID: tabPeers, Label: kit.T("Peers"), Content: peersTab()},
		kit.Tab{ID: tabLimits, Label: kit.T("Limits"), Content: limitsTab()},
	)))
})
