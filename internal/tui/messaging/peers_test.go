package messaging_test

import (
	"strings"
	"testing"

	"github.com/lotekrelay/matrix/style"

	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1/peersv1connect"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

func paired(t *testing.T, conn link.Conn) []*peersv1.Peer {
	t.Helper()
	return ask(t, peersv1connect.NewPeersServiceClient(conn).List, &peersv1.ListRequest{}).GetPeers()
}

// line opens the dialog that lets another icebath in, and returns the line it copies.
func line(r *harness.Rig, shot string) string {
	r.T.Helper()
	can(r, "Let another one in", "i")
	r.See("Whoever has this line can use the agent of this profile as you do.")
	if !r.Shows("••••") {
		r.T.Fatal("The line shows before the person asked for it.")
	}
	r.Shot(shot)
	press(r, "Copy the line")
	text, err := r.Terminal().ReadClipboard()
	if err != nil || !strings.HasPrefix(text, "icebath-pair:") {
		r.T.Fatalf("The clipboard holds %q: %v", text, err)
	}
	r.Keys("esc")
	r.Gone("Whoever has this line")
	return text
}

// joins pairs a window's icebath with another by its line, after a line that is none and a name the server refuses.
func joins(r *harness.Rig, text, name, shot string) {
	r.T.Helper()
	can(r, "Pair with one", "n")
	r.See("Pair with another icebath")
	r.Type("not a line")
	r.See("That is not a pairing line.")
	fill(r, "Pairing line", text)
	r.See("It is read.")
	r.TabTo("textbox", "Name here")
	r.Type("Not A Name!")
	r.Keys("enter")
	r.See("Nothing was saved.")
	r.See("Not A Name!")
	r.Shot(shot)
	if len(paired(r.T, r.Conn)) != 0 {
		r.T.Fatal("A refused pairing was saved.")
	}
	fill(r, "Name here", name)
	r.Keys("enter")
	r.Until("the pairing", func() bool {
		all := paired(r.T, r.Conn)
		return len(all) == 1 && all[0].GetName() == name && all[0].GetKeyed()
	})
	r.Gone("Pair with another icebath")
	r.See("answers")
}

// TestTwoIcebathsPair pairs two isolated servers with each other from one window that goes from one to the other, sends work across, shares a
// room, and unpairs them.
func TestTwoIcebathsPair(t *testing.T) {
	sizes(t, func(t *testing.T, name string, size style.Size) {
		m := harness.NewModel(t)
		one, two := harness.Other(t), harness.Other(t)
		r := start(t, harness.Options{Size: size, Joins: true})
		to := func(address string) {
			t.Helper()
			r.Move(address)
			_, host, _ := strings.Cut(address, "@")
			r.Until("the window to work on "+host, func() bool {
				here := r.Link.Here()
				return strings.Contains(here.Reach.Server, host) && here.Connected
			})
		}
		listed := func() {
			t.Helper()
			r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Other icebaths" })
		}
		to(one)
		m.Connect(t, r.Conn)
		profiles(t, r.Conn, "reviewer")
		r.Go("Other icebaths")
		r.See("No other icebath yet")
		first := line(r, "peers-invite-"+name)
		to(two)
		m.Connect(t, r.Conn)
		r.See("No other icebath yet")
		second := line(r, "peers-invite-two-"+name)
		if first == second {
			t.Fatal("Both icebaths made the same line.")
		}
		joins(r, first, "atlas", "peers-refused-"+name)
		to(one)
		r.See("No other icebath yet")
		joins(r, second, "studio", "peers-refused-two-"+name)
		listed()
		if name == "small" {
			r.Keys("enter")
			r.See("Unpair")
		}
		r.Shot("peers-" + name)

		m.On("Summarize", harness.Say{Text: hostile})
		can(r, "Work there", "w")
		r.See("Nothing was sent to studio yet.")
		r.Type("Summarize the logs")
		r.Keys("enter")
		harmless(t, r)
		r.See("done")
		r.Shot("peers-work-" + name)
		runs := func() []*peersv1.StartedRun {
			return ask(t, peersv1connect.NewPeersServiceClient(r.Conn).Runs, &peersv1.RunsRequest{}).GetRuns()
		}
		if len(runs()) != 1 || !runs()[0].GetFinished() {
			t.Fatalf("The server keeps %v.", runs())
		}
		press(r, "Forget it")
		r.Until("the work to be forgotten", func() bool { return len(runs()) == 0 })

		// A room is shared with the other one, which gets a copy, and taken back.
		made := ask(t, roomsv1connect.NewRoomsServiceClient(r.Conn).Create, &roomsv1.CreateRequest{Name: "Shared", Members: []*roomsv1.Member{{Profile: "default"}, {Profile: "reviewer"}}}).GetRoom()
		room := func() {
			t.Helper()
			r.Go("Rooms")
			r.Until("the rooms", func() bool { return r.Focus() == "listbox Rooms" })
			r.Keys("o")
			r.See("Nobody said anything yet.")
			press(r, "Sharing")
		}
		room()
		r.See("Who has Shared")
		press(r, "Share with studio")
		r.See("Everything said in this room goes to studio")
		r.Keys("y")
		r.See("studio has a copy")
		r.Shot("room-sharing-" + name)
		r.Keys("esc", "esc")
		to(two)
		r.Until("the copy", func() bool { all := rooms(t, r.Conn, false); return len(all) == 1 && all[0].GetReplica() })
		room()
		r.See("Copied")
		r.Shot("room-copy-" + name)
		r.Keys("esc", "esc")
		to(one)
		room()
		press(r, "Stop sharing with studio")
		r.See("Stop sharing with studio?")
		r.Keys("y")
		r.Until("the copy to go", func() bool { return len(roomState(t, r.Conn, made.GetId()).GetRoom().GetShares()) == 0 })
		r.Keys("esc", "esc")

		r.Go("Other icebaths")
		for _, side := range []struct{ address, peer string }{{one, "studio"}, {two, "atlas"}} {
			to(side.address)
			r.See(side.peer)
			if name == "small" {
				r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Other icebaths" })
				r.Keys("enter")
			}
			can(r, "Unpair", "x")
			r.See("Unpair " + side.peer + "?")
			r.Keys("y")
			r.Until("no pairing", func() bool { return len(paired(t, r.Conn)) == 0 })
			r.See("No other icebath yet")
		}
	})
}
