package messaging_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lotekrelay/matrix/style"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

func rooms(t *testing.T, conn link.Conn, disbanded bool) []*roomsv1.Room {
	t.Helper()
	return ask(t, roomsv1connect.NewRoomsServiceClient(conn).List, &roomsv1.ListRequest{Disbanded: disbanded}).GetRooms()
}

func roomState(t *testing.T, conn link.Conn, id string) *roomsv1.StateResponse {
	t.Helper()
	return ask(t, roomsv1connect.NewRoomsServiceClient(conn).State, &roomsv1.StateRequest{Room: id, Disbanded: true})
}

// TestARoomOfAgents makes a room of two agents, talks in it, answers what one of them asks for once all of it was seen, says what the room is
// for, renames it and ends it.
func TestARoomOfAgents(t *testing.T) {
	sizes(t, func(t *testing.T, name string, size style.Size) {
		m := harness.NewModel(t)
		r := start(t, harness.Options{Size: size, Prepare: func(_ string, conn link.Conn) { m.Connect(t, conn); profiles(t, conn, "reviewer", "builder") }})
		r.Go("Rooms")
		r.See("No room yet")
		can(r, "New room", "n")
		r.See("Who answers in it")
		r.Type("Architecture review")
		r.Shot("rooms-new-" + name)
		r.Keys("enter")
		r.Until("the room", func() bool { all := rooms(t, r.Conn, false); return len(all) == 1 && len(all[0].GetMembers()) == 2 })
		id := rooms(t, r.Conn, false)[0].GetId()
		r.See("Nobody said anything yet.")
		field := func() string { return r.Focus() }
		r.Until("the field to have the keyboard", func() bool { return strings.HasPrefix(field(), "textbox") })

		m.On("split the gateway", harness.Say{Text: hostile})
		r.Type("Should we split the gateway?")
		r.Keys("enter")
		harmless(t, r)
		r.Until("the end of the discussion", func() bool { return !roomState(t, r.Conn, id).GetRoom().GetStatus().GetWorking() })
		r.See("quiet")
		r.Shot("room-" + name)

		// The handle of a member is offered as it is typed.
		handle := rooms(t, r.Conn, false)[0].GetMembers()[1].GetHandle()
		r.Type("@" + handle[:3])
		r.See("Tab completes @" + handle)
		r.Keys("tab")
		long := "rm -rf ./build-output" + strings.Repeat(" ./another-folder-of-the-build", 120) + " ./the-last-one"
		m.On("remove the build", harness.Say{Tool: "terminal", Args: map[string]any{"command": long}}, harness.Say{Text: "It is gone."})
		r.Type("remove the build folder")
		r.Keys("enter")
		r.Until("the request", func() bool { return len(roomState(t, r.Conn, id).GetRoom().GetStatus().GetApprovals()) == 1 })
		r.See("@" + handle + " asks:")
		if !strings.HasPrefix(field(), "textbox") {
			t.Fatalf("What arrived took the keyboard from the field to %s.", field())
		}
		r.Shot("room-asks-" + name)
		press(r, "Answer @"+handle)
		r.See("Allow once")
		r.See("It can be allowed once you saw")
		r.Shot("room-approval-" + name)
		r.Keys("y")
		if got := roomState(t, r.Conn, id).GetRoom().GetStatus().GetApprovals(); len(got) != 1 || got[0].GetChoice() != "" {
			t.Fatal("It was allowed before all of it was seen.")
		}
		for range 40 {
			if !r.Shows("It can be allowed once you saw") {
				break
			}
			r.Keys("space")
		}
		if !strings.Contains(strings.Join(strings.Fields(r.Text()), ""), "./the-last-one") {
			t.Fatalf("The end of the command does not show:\n%s", r.Text())
		}
		r.Keys("y")
		r.See("It is gone.")

		// A reply that fails stands with the member it is of.
		m.On("break now", harness.Say{Fail: 401})
		r.Until("the field to have the keyboard", func() bool {
			if !strings.HasPrefix(field(), "textbox") {
				r.Keys("tab")
			}
			return strings.HasPrefix(field(), "textbox")
		})
		r.Type("@" + handle + " break now")
		r.Keys("enter")
		r.See("@" + handle + " could not reply.")
		r.Until("a quiet room", func() bool { return !roomState(t, r.Conn, id).GetRoom().GetStatus().GetWorking() })

		press(r, "Purpose")
		r.See("Every member reads it.")
		r.Type("Decide how the gateway is split")
		r.Shot("room-purpose-" + name)
		r.Keys("enter")
		r.Until("the purpose", func() bool {
			now := roomState(t, r.Conn, id).GetSettings().GetPurpose()
			if now != "" && now != "Decide how the gateway is split" {
				t.Fatalf("The purpose is %q.", now)
			}
			return now != ""
		})
		r.Gone("Every member reads it.")

		press(r, "Members")
		r.See("The profile")
		press(r, "Change the members")
		r.See("They answer in this order.")
		press(r, "Add reviewer")
		r.Shot("room-members-" + name)
		press(r, "Save")
		r.Until("three members", func() bool { return len(roomState(t, r.Conn, id).GetRoom().GetMembers()) == 3 })

		press(r, "Rename")
		fill(r, "Name", "Gateway")
		r.Keys("enter")
		r.Until("the new name", func() bool { return rooms(t, r.Conn, false)[0].GetName() == "Gateway" })
		r.See("Rooms / Gateway")
		r.See("Message Gateway")
		r.Until("a quiet room", func() bool { return !roomState(t, r.Conn, id).GetRoom().GetStatus().GetWorking() })
		press(r, "Disband")
		r.See("Disband Gateway?")
		r.Keys("y")
		r.Until("a disbanded room", func() bool { return len(rooms(t, r.Conn, false)) == 0 && len(rooms(t, r.Conn, true)) == 1 })
		r.See("This room is over.")
		r.Keys("esc")
		r.See("No room yet")
	})
}

// TestARoomHoldsFiles puts a file into a room, takes one out again, and saves it on this computer.
func TestARoomHoldsFiles(t *testing.T) {
	m := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		m.Connect(t, conn)
		profiles(t, conn, "reviewer")
		ask(t, roomsv1connect.NewRoomsServiceClient(conn).Create, &roomsv1.CreateRequest{Name: "Files", Members: []*roomsv1.Member{{Profile: "default"}, {Profile: "reviewer"}}})
	}})
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "numbers.csv"), []byte("one,two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Go("Rooms")
	r.See("Files")
	r.Keys("enter")
	id := rooms(t, r.Conn, false)[0].GetId()
	give := func() {
		t.Helper()
		press(r, "Add a file")
		r.See("Add a file from this computer")
		r.See("numbers.csv")
		r.Shot("room-attach")
		for range 12 {
			if !r.Shows("Add a file from this computer") {
				break
			}
			r.Keys("enter")
			r.Keys("down")
		}
		r.See("Goes with your next message: numbers.csv")
	}
	give()
	press(r, "Take it out")
	r.Gone("Goes with your next message")
	give()
	r.TabTo("textbox", "")
	r.Type("Look at these")
	r.Keys("enter")
	files := func() []*roomsv1.Attachment {
		return ask(t, roomsv1connect.NewRoomsServiceClient(r.Conn).Files, &roomsv1.FilesRequest{Room: id}).GetFiles()
	}
	r.Until("the file in the room", func() bool { return len(files()) == 1 && files()[0].GetFile().GetName() == "numbers.csv" })
	r.See("With numbers.csv")
	press(r, "Files")
	r.See("Files in Files")
	r.See("from you")
	r.Shot("room-files")
	press(r, "Save")
	r.See("It is saved as")
	work, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(work, "numbers.csv")); err != nil || string(got) != "one,two\n" {
		t.Fatalf("The saved file holds %q: %v", got, err)
	}
}
