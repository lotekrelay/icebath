package web

import (
	"fmt"
	"testing"
	"time"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"
)

// msgRooms reads the rooms of the server.
func msgRooms(r *rig, disbanded bool) []*roomsv1.Room {
	r.t.Helper()
	return ask(r, roomsv1connect.NewRoomsServiceClient(r.Conn).List, &roomsv1.ListRequest{Disbanded: disbanded}).GetRooms()
}

// TestMessagingRooms makes a room of two agents, talks in it, answers what one of them asks for, and ends it.
func TestMessagingRooms(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "rooms", Prepare: func(r *rig) { m.Connect(t, r.Conn); msgProfiles(r, "reviewer", "builder") }})
	r.Allow("400", "409")
	r.See("No room yet")
	r.Press("Escape")
	r.Until("the button", `![...document.querySelectorAll('.page:not([hidden]) .ph .btn')].at(-1).disabled`)
	r.Press("n")
	r.Until("the form", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'Name'`)
	r.Type("Architecture review")
	r.Shot("rooms-new")
	r.Press("Enter")
	r.Eventually("the room", func() bool { return len(msgRooms(r, false)) == 1 && len(msgRooms(r, false)[0].GetMembers()) == 2 })
	id := msgRooms(r, false)[0].GetId()
	r.Until("the room on the page", `!`+inDialog+` && `+msgDetail+`?.querySelector('h2')?.innerText === 'Architecture review'`)

	// Two agents answer, and what they wrote is only text.
	m.On("split the gateway", say{Text: msgHostile})
	r.Reach("Message Architecture review")
	r.Type("Should we split the gateway?")
	r.Press("Enter")
	r.Within(4*patience, "a reply", `document.querySelector('.r-reply .md')`)
	r.Until("who said it", `/^@/.test(document.querySelector('.r-reply header b').innerText)`)
	r.msgHarmless(".r-reply .md")
	r.Within(4*patience, "the end of the discussion", ``+msgDetail+`.querySelector('.dh .st').innerText === 'quiet'`)
	r.Shot("rooms")

	// The handle of a member is offered as it is typed.
	handle := msgRooms(r, false)[0].GetMembers()[1].GetHandle()
	r.Reach("Message Architecture review")
	r.Type("@" + handle[:3])
	r.Until("the offer", `document.querySelector('.handles .m.at')?.innerText.includes(`+quoted(handle)+`)`)
	r.Press("Tab")
	r.Until("the handle in the message", `document.activeElement.value === `+quoted("@"+handle+" "))
	m.On("remove the build", say{Tool: "terminal", Args: map[string]any{"command": "rm -rf ./build-output"}}, say{Text: "It is gone."})
	r.Type("remove the build folder")
	r.Press("Enter")
	r.Within(4*patience, "the request", `document.querySelector('.r-log .ask .cmdline')?.innerText.includes('rm -rf')`)
	// What arrives never takes the focus from where the person types.
	r.Until("the focus still in the field", `document.activeElement.matches('.composer textarea')`)
	r.Until("the number at the place", `[...document.querySelectorAll('.places a')].find(a => a.innerText.startsWith('Messaging')).querySelector('b.need')`)
	r.Shot("rooms-asks")
	r.ReachBack("Allow once")
	r.Press("Enter")
	r.Within(4*patience, "the reply after it", `document.querySelector('.r-log').innerText.includes('It is gone.')`)

	// A reply that fails stands with the member it is of.
	m.On("break now", say{Fail: 401})
	r.Reach("Message Architecture review")
	r.Type("@" + handle + " break now")
	r.Press("Enter")
	r.Within(4*patience, "the failure", `[...document.querySelectorAll('.r-line.bad')].some(l => l.innerText.includes(`+quoted("@"+handle)+`))`)

	r.msgTabTo("About the room", "Purpose")
	r.Reach("What the room is for")
	r.Type("Decide how the gateway is split")
	r.Reach("Save")
	r.Press("Enter")
	r.Eventually("the purpose", func() bool {
		return ask(r, roomsv1connect.NewRoomsServiceClient(r.Conn).Settings, &roomsv1.SettingsRequest{Room: id}).GetSettings().GetPurpose() == "Decide how the gateway is split"
	})
	r.Shot("rooms-purpose")
	r.ReachBack("More for this room")
	r.Press("Enter")
	r.Until("the menu", `document.activeElement.innerText === 'Rename'`)
	r.Press("Enter")
	r.Until("the field", inDialog+` && document.activeElement.value === 'Architecture review'`)
	r.Clear()
	r.Type("Gateway")
	r.Press("Enter")
	r.Eventually("the new name", func() bool { return msgRooms(r, false)[0].GetName() == "Gateway" })
	r.Until("the dialog to go", `!`+inDialog)
	r.Until("the name over the room", msgDetail+`.querySelector('h2').innerText === 'Gateway'`)
	// The server refuses to end a room while a reply is on its way, so the room is let come to rest.
	r.Within(4*patience, "a quiet room", ``+msgDetail+`.querySelector('.dh .st').innerText === 'quiet'`)
	r.ReachBack("More for this room")
	r.Press("Enter")
	r.Until("the menu", `document.activeElement.innerText === 'Rename'`)
	r.Press("End", "Enter")
	r.msgConfirms("Disband Gateway?")
	r.Eventually("a disbanded room", func() bool { return len(msgRooms(r, false)) == 0 && len(msgRooms(r, true)) == 1 })
}

// TestMessagingRoomFiles puts a file into a room, takes one out again, and reads it back from the server.
func TestMessagingRoomFiles(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "rooms", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		msgProfiles(r, "reviewer")
		ask(r, roomsv1connect.NewRoomsServiceClient(r.Conn).Create, &roomsv1.CreateRequest{Name: "Files", Members: []*roomsv1.Member{{Profile: "default"}, {Profile: "reviewer"}}})
	}})
	r.Until("the room", msgDetail+`?.querySelector('h2')?.innerText === 'Files' && document.querySelector('.composer input[type=file]')`)
	r.Press("Escape")
	id := msgRooms(r, false)[0].GetId()
	// The browser's own file dialog is out of a test's reach, so the files are handed to the field it fills.
	give := func(name string) {
		t.Helper()
		r.Eval(`(() => { const i = document.querySelector('.composer input[type=file]'), d = new DataTransfer(); d.items.add(new File(['one,two\n'], `+quoted(name)+`, { type: 'text/csv' })); i.files = d.files; i.dispatchEvent(new Event('change')) })()`, nil)
		r.Until("the file "+name, `[...document.querySelectorAll('.staged')].some(s => s.innerText.includes(`+quoted(name)+`))`)
	}
	give("wrong.csv")
	r.Reach("Take out wrong.csv")
	r.Press("Enter")
	r.Until("it to go", `!document.querySelector('.staged')`)
	give("numbers.csv")
	r.Reach("Message Files")
	r.Type("Look at these")
	r.Press("Enter")
	client := roomsv1connect.NewRoomsServiceClient(r.Conn)
	r.Eventually("the file in the room", func() bool {
		all := ask(r, client.Files, &roomsv1.FilesRequest{Room: id}).GetFiles()
		return len(all) == 1 && all[0].GetFile().GetName() == "numbers.csv" && string(ask(r, client.Download, &roomsv1.DownloadRequest{Room: id, File: all[0].GetFile().GetId()}).GetData()) == "one,two\n"
	})
	r.msgTabTo("About the room", "Files")
	r.Until("it on the page", `document.querySelector('table[aria-label="Files"]')?.innerText.includes('numbers.csv')`)
}

// TestMessagingRoomShared shares a room with a second icebath, writes to the copy there, and has the copy take the room over.
func TestMessagingRoomShared(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "rooms", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		msgProfiles(r, "reviewer")
		ask(r, roomsv1connect.NewRoomsServiceClient(r.Conn).Create, &roomsv1.CreateRequest{Name: "Shared", Members: []*roomsv1.Member{{Profile: "default"}, {Profile: "reviewer"}}})
	}})
	r.Allow("503", "412", "404")
	other := r.msgSecond(t)
	m.Connect(t, other.Conn)
	msgPairUp(r, other, "studio")
	msgPairUp(other, r, "atlas")
	r.Until("the room", msgDetail+`?.querySelector('h2')?.innerText === 'Shared'`)
	r.Press("Escape")
	r.msgTabTo("About the room", "Sharing")
	r.Reach("Share with studio")
	r.Press("Enter")
	r.msgConfirms("Share it with studio?")
	r.Within(4*patience, "the copy", `[...document.querySelectorAll('.line .st')].some(s => s.innerText === 'has a copy')`)
	r.Shot("rooms-sharing")
	for end := time.Now().Add(4 * patience); len(msgRooms(other, false)) == 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("The other icebath never got the room.")
		}
	}
	if copied := msgRooms(other, false)[0]; !copied.GetReplica() || copied.GetName() != "Shared" {
		t.Fatalf("The other icebath has %v.", copied)
	}
	r.Reach("Stop sharing with studio")
	r.Press("Enter")
	r.msgConfirms("Stop sharing with studio?")
	r.Within(4*patience, "no copy", `[...document.querySelectorAll('.line .st')].every(s => s.innerText !== 'has a copy')`)

	// Shared once more, the other icebath takes the room over.
	r.Within(4*patience, "the copy gone", `[...document.querySelectorAll('.line .st')].some(s => s.innerText === 'not shared')`)
	r.Reach("Share with studio")
	r.Press("Enter")
	r.msgConfirms("Share it with studio?")
	other.tab = newTab(t)
	other.Size(1440, 900)
	other.Allow("503", "412", "404")
	other.Go(other.LaunchURL(nil))
	other.Until("the window", "document.querySelector('.app .page:not([hidden])')")
	other.Visit("rooms?tab=sharing")
	other.Within(4*patience, "the copy", msgDetail+`?.innerText.includes('When the host is gone')`)
	other.Press("Escape")
	other.Shot("rooms-copy")
	other.Reach("Why")
	other.Type("The first host is gone")
	other.Reach("Host it here")
	other.Press("Enter")
	other.msgConfirms("Host the room here?")
	other.Eventually("the room hosted there", func() bool {
		all := msgRooms(other, false)
		return len(all) == 1 && all[0].GetHere() && !all[0].GetReplica()
	})
}

// TestMessagingRoomLimits lets a discussion go on that paused at its limit, and changes who sits in the room.
func TestMessagingRoomLimits(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "rooms", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		msgProfiles(r, "reviewer", "builder")
		msgSet(r, "rooms.discussion.max_rounds", "1")
		ask(r, roomsv1connect.NewRoomsServiceClient(r.Conn).Create, &roomsv1.CreateRequest{Name: "Limits", Members: []*roomsv1.Member{{Profile: "default"}, {Profile: "reviewer"}}})
		// More happened in the room than it shows at first.
		client := roomsv1connect.NewRoomsServiceClient(r.Conn)
		id := ask(r, client.List, &roomsv1.ListRequest{}).GetRooms()[0].GetId()
		for i := range 70 {
			ask(r, client.Rename, &roomsv1.RenameRequest{Room: id, Name: fmt.Sprintf("Limits %d", i)})
		}
		ask(r, client.Rename, &roomsv1.RenameRequest{Room: id, Name: "Limits"})
	}})
	r.Allow("400", "409", "412")
	id := msgRooms(r, false)[0].GetId()
	state := func() *roomsv1.Room {
		return ask(r, roomsv1connect.NewRoomsServiceClient(r.Conn).State, &roomsv1.StateRequest{Room: id}).GetRoom()
	}
	r.Until("the room", msgDetail+`?.querySelector('h2')?.innerText === 'Limits' && document.querySelector('.composer textarea')`)
	r.Press("Escape")
	r.Until("the newest events and the way to the others", `document.querySelectorAll('.r-line').length === 60 && document.querySelector('.r-log .btn')?.innerText === 'Earlier'`)
	r.Reach("Earlier")
	r.Press("Enter")
	r.Until("the first event", `document.querySelector('.r-log').innerText.includes('made the room with @default and @reviewer.') && document.querySelectorAll('.r-line').length === 72`)
	r.Reach("Message Limits")
	r.Type("What do you think?")
	r.Press("Enter")
	r.Within(4*patience, "the pause", `document.querySelector('.r-log').innerText.includes('The discussion paused at its limit.')`)
	r.Until("the end of the log, where the person's own message is", `(l => l.scrollTop + l.clientHeight > l.scrollHeight - 40)(document.querySelector('.r-log'))`)
	r.Shot("rooms-paused")
	r.ReachBack("Let it go on")
	r.Press("Enter")
	r.Eventually("one more batch", func() bool { return state().GetStatus().GetPause().GetGrants() == 1 })
	r.Within(4*patience, "a quiet room", msgDetail+`.querySelector('.dh .st').innerText === 'quiet'`)

	r.msgTabTo("About the room", "Members")
	r.Reach("Change the members")
	r.Press("Enter")
	r.Until("the seats", inDialog+`?.querySelectorAll('.seat').length === 2`)
	r.Reach("Add builder")
	r.Press("Enter")
	r.Until("a third seat", inDialog+`.querySelectorAll('.seat').length === 3`)
	r.Shot("rooms-seats")
	r.Reach("Save")
	r.Press("Enter")
	// The server changes no members while somebody replies, and the form stays with its sentence until it does.
	for end := time.Now().Add(4 * patience); len(state().GetMembers()) != 3 && time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if r.Has("[role=dialog] .outcome.bad") {
			r.Press("Enter")
		}
	}
	r.Eventually("three members", func() bool { return len(state().GetMembers()) == 3 })
	r.Until("them over the room", `!`+inDialog+` && document.querySelectorAll('.present .who').length === 3`)
}
