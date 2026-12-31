package web

import (
	"fmt"
	"net"
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1/gatewayv1connect"
	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1/peersv1connect"
	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1/botsv1connect"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"
)

// TestMessagingAppRefused has the chat app turn the agent away: the page says why in the words of the server, and connects once it is let in.
func TestMessagingAppRefused(t *testing.T) {
	n := msgIRC(t)
	n.Refuse("Password incorrect")
	r := open(t, options{Path: "chat-apps/irc", Prepare: n.connect})
	r.msgArrivedAt("why", `shown('.d .note.warn')?.innerText.includes('Password incorrect')`)
	if app := msgApp(r, "irc"); !strings.Contains(app.GetProblem(), "rejected registration") || !app.GetWaits() {
		t.Fatalf("The server has the app as %v.", app)
	}
	r.Shot("app-turned-away")
	n.Refuse("")
	r.Reach("Reconnect")
	r.Press("Enter")
	r.Eventually("a connected app", func() bool { return msgApp(r, "irc").GetState() == gatewayv1.State_STATE_CONNECTED })
	r.Until("no reason any more", `!shown('.d .note.warn') && shown('.dh .st').innerText === `+quoted(msgApp(r, "irc").GetStanding()))
}

// TestMessagingAppFix has an app that cannot reach its service: the server offers a setting that may help and asks first, and the page turns it on with
// that question. Every way out of the test's network is closed, so the app fails again after it.
func TestMessagingAppFix(t *testing.T) {
	r := open(t, options{Path: "chat-apps/telegram", Prepare: func(r *rig) {
		msgSet(r, "gateway.telegram.token", `"123456789:abcdefghijklmnopqrstuvwxyzABCDEFGHI"`, "gateway.telegram.enabled", "true")
	}})
	r.Allow("412", "400")
	r.Eventually("something to fix", func() bool { return msgApp(r, "telegram").GetFixAsk() != "" })
	ask := msgApp(r, "telegram").GetFixAsk()
	r.msgArrivedAt("the button", `shownAll('.dh .btn').some(b => b.innerText.startsWith('Fix it'))`)
	r.Shot("app-fix")
	r.Reach("Fix it")
	r.Press("Enter")
	r.Until("the server's own question", inDialog+`?.innerText.includes(`+quoted(ask)+`)`)
	r.msgConfirms("Fix Telegram?")
	r.Eventually("the setting", func() bool { return value(r, "gateway.telegram.discover_ips") == "true" })
	r.Until("what the server did", `shown('.d > .outcome.good')?.innerText.includes('is on, and Telegram is reconnecting.')`)
}

// TestMessagingAppNote has an app ask something of the person while it is connected: it stands over the app in the words of the server.
func TestMessagingAppNote(t *testing.T) {
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(free.Addr().String())
	free.Close()
	r := open(t, options{Path: "chat-apps/a2a", Prepare: func(r *rig) {
		// Without a token it listens on this computer alone, whatever address it is given, and says so.
		msgSet(r, "gateway.a2a.host", "0.0.0.0", "gateway.a2a.port", port, "gateway.a2a.enabled", "true")
	}})
	r.Eventually("a note", func() bool { return msgApp(r, "a2a").GetNote() != "" })
	r.msgArrivedAt("it on the page", `shown('section.ask .asks-you')?.innerText.includes(`+quoted(msgApp(r, "a2a").GetNote())+`)`)
	r.Until("the mark that it needs the person", `shown('.srv[aria-current]').classList.contains('need')`)
	r.Shot("app-note")
}

// TestMessagingCatalogOffline shows what a person sees when the catalog of more chat apps cannot be read.
func TestMessagingCatalogOffline(t *testing.T) {
	r := open(t, options{Path: "chat-apps"})
	r.msgArrivedAt("why there are no more", `shownAll('.note.warn').some(n => n.innerText.startsWith('The catalog of more chat apps could not be read.'))`)
	r.Reach("The catalog of more")
	r.Press("Enter")
	r.Until("the reason of the server", `shown('.note.warn details[open] p')?.innerText.includes('extension catalog')`)
	r.Shot("apps-offline")
	r.Reach("Try again")
}

// TestMessagingMoveWaits moves a conversation to an app that is not connected: the move waits for it, and the person stops it.
func TestMessagingMoveWaits(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "chat-apps/irc?tab=chats", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		(&msgNetwork{Host: "127.0.0.1", Port: "1"}).connect(r)
		msgSet(r, "gateway.irc.home_channel", "alice")
	}})
	r.Allow("400", "412")
	session := begin(r, "Plan the garden")
	r.Eval("location.reload()", nil)
	r.msgArrivedAt("the conversation to pick", `shownAll('select option').some(o => o.value === `+quoted(session)+`)`)
	r.Until("it picked", `shown('.d select').value === `+quoted(session))
	r.Reach("Move it there")
	r.Press("Enter")
	r.msgAnswered("waits for the app to take it")
	r.Shot("app-move-waits")
	r.Reach("Stop the move")
	r.Press("Enter")
	r.Eventually("the move stopped", func() bool {
		return ask(r, gatewayv1connect.NewGatewayServiceClient(r.Conn).HandoffState, &gatewayv1.HandoffStateRequest{Session: session}).GetState() == gatewayv1.HandoffStatus_HANDOFF_STATUS_FAILED
	})
	r.See("It stays here.")
	r.See("You stopped the move.")
}

// msgAnswered presses Enter again for as long as the server refuses because something still runs, until the page shows a text.
func (r *rig) msgAnswered(text string) {
	r.t.Helper()
	r.Eventually("the text "+text, func() bool {
		if r.Shows(text) {
			return true
		}
		if r.Has(".page:not([hidden]) form .outcome.bad") {
			r.Press("Enter")
		}
		return false
	})
}

// TestMessagingBotStates stops a message that runs, reads messages older than the newest twenty, and lets messages of other bots in again after the guard
// against loops paused them.
func TestMessagingBotStates(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	m.On("think for long", say{Until: hold})
	message := func(r *rig, i int) *botsv1.Message {
		return ask(r, botsv1connect.NewBotsServiceClient(r.Conn).Deliver, &botsv1.DeliverRequest{Id: fmt.Sprintf("%032x", i), Bot: "reviewer", Text: "Hello", FromHandle: "critic", FromName: "Critic", FromConnection: "elsewhere"}).GetMessage()
	}
	r := open(t, options{Path: "bots/reviewer", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		msgProfiles(r, "reviewer")
		client := botsv1connect.NewBotsServiceClient(r.Conn)
		ask(r, client.Add, &botsv1.AddRequest{Name: "reviewer"})
		for i := range 24 {
			ask(r, client.Send, &botsv1.SendRequest{Bot: "reviewer", Text: fmt.Sprintf("Number %d", i), Wait: 60})
		}
	}})
	r.Allow("400", "409", "412")
	client := botsv1connect.NewBotsServiceClient(r.Conn)
	r.msgArrivedAt("the newest twenty", `shownAll('.msg').length === 20`)
	r.Reach("Older messages")
	r.Press("Enter")
	r.Until("all of them", `shownAll('.msg').length === 24 && shownAll('.msg').at(-1).innerText.includes('Number 0')`)

	r.ReachBack("Message @reviewer")
	r.Type("think for long")
	r.Press("Enter")
	r.Until("a message that runs", `shownAll('.msg .btn').some(b => b.innerText === 'Stop')`)
	r.Shot("bots-running")
	r.ReachBack("Stop")
	r.Press("Enter")
	r.Eventually("a stopped message", func() bool {
		newest := ask(r, client.Messages, &botsv1.MessagesRequest{Bot: "reviewer", Limit: 1}).GetMessages()[0]
		return newest.GetStatus() == "cancelled" && newest.GetText() != ""
	})
	r.Until("it on the page", `shown('.msg .st').innerText === 'cancelled'`)

	ask(r, configv1connect.NewConfigServiceClient(r.Conn).SetAll, &configv1.SetAllRequest{Profile: "reviewer", Values: []*configv1.KeyValue{{Key: "bots.loop_messages", Value: "1"}}})
	message(r, 1)
	message(r, 2)
	r.Eventually("the pause", func() bool { return msgBot(r, "reviewer").GetStanding().GetPaused() != nil })
	r.Until("why, on the page", `shown('.d .note.warn')?.innerText.includes('Bots kept answering each other')`)
	r.Shot("bots-paused")
	r.Reach("Let messages in now")
	r.Press("Enter")
	r.Eventually("no pause", func() bool { return msgBot(r, "reviewer").GetStanding().GetPaused() == nil })
}

// TestMessagingPeerStop stops work that runs on another icebath.
func TestMessagingPeerStop(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	m.On("think for long", say{Until: hold})
	r := open(t, options{Path: "peers/studio?tab=work"})
	r.Allow("404", "503")
	other := r.msgSecond(t)
	m.Connect(t, other.Conn)
	msgPairUp(r, other, "studio")
	r.Eval("location.reload()", nil)
	r.msgArrivedAt("the peer", `shown('.d textarea')`)
	r.Reach("What studio should do")
	r.Type("think for long")
	r.Reach("Send it")
	r.Press("Enter")
	r.Until("work that runs", `shown('.msg .st.run')`)
	r.Reach("Stop")
	r.Press("Enter")
	r.Eventually("stopped work", func() bool {
		all := ask(r, peersv1connect.NewPeersServiceClient(r.Conn).Runs, &peersv1.RunsRequest{}).GetRuns()
		return len(all) == 1 && all[0].GetFinished() && all[0].GetStanding().GetStatus() == "cancelled"
	})
	r.Until("it on the page", `shown('.msg .st').innerText === 'cancelled'`)
}

// TestMessagingRoomAway seats an agent of another icebath in a room. That icebath then takes no seat any more, so the reply hangs: it is tried again once the
// other one agrees, and given up the next time.
func TestMessagingRoomAway(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "rooms", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("400", "403", "409", "412", "503")
	other := r.msgSecond(t)
	m.Connect(t, other.Conn)
	msgPairUp(r, other, "studio")
	msgSet(other, "server.public_url", "http://"+other.Address)
	r.msgArrivedAt("the button", `!shownAll('.ph .btn').at(-1).disabled`)
	r.Press("n")
	r.Until("the form", inDialog+` && [...`+inDialog+`.querySelectorAll('.btn')].some(b => b.innerText === 'Add one on studio')`)
	r.Type("Across")
	r.Reach("Add one on studio")
	r.Press("Enter")
	r.Reach("Handle")
	r.Type("faraway")
	r.Press("Enter")
	client := roomsv1connect.NewRoomsServiceClient(r.Conn)
	r.Eventually("a room with somebody away", func() bool {
		all := msgRooms(r, false)
		return len(all) == 1 && len(all[0].GetMembers()) == 2 && all[0].GetMembers()[1].GetPeer() == "studio"
	})
	id := msgRooms(r, false)[0].GetId()
	status := func() *roomsv1.Status {
		return ask(r, client.State, &roomsv1.StateRequest{Room: id}).GetRoom().GetStatus()
	}
	m.On("Are you there", say{Text: "I am here."})
	write := func(text string) {
		t.Helper()
		r.Reach("Message Across")
		r.Type(text)
		r.Press("Enter")
	}
	r.Until("the room", `shown('.composer textarea')`)
	write("@faraway Are you there?")
	r.Within(4*patience, "a reply from away", `shownAll('.r-reply').some(e => e.innerText.includes('@faraway') && e.innerText.includes('I am here.'))`)
	r.Shot("rooms-away")

	msgSet(other, "approvals.mode", `"off"`)
	write("@faraway Are you there again?")
	r.Within(6*patience, "a reply that hangs", `shownAll('.note.need').some(n => n.innerText.includes('@faraway has not replied.'))`)
	if pending := status().GetPending(); len(pending) != 1 || !pending[0].GetRetry() {
		t.Fatalf("The server has waiting: %v", pending)
	}
	r.Shot("rooms-hanging")
	msgSet(other, "approvals.mode", "manual")
	before := len(ask(r, client.Log, &roomsv1.LogRequest{Room: id}).GetEvents())
	r.ReachBack("Try again")
	r.Press("Enter")
	r.Within(6*patience, "the reply after all", `shownAll('.r-reply').filter(e => e.innerText.includes('@faraway')).length === 2`)
	if after := len(ask(r, client.Log, &roomsv1.LogRequest{Room: id}).GetEvents()); after <= before {
		t.Fatal("The server has no new event.")
	}

	msgSet(other, "approvals.mode", `"off"`)
	write("@faraway Are you there once more?")
	r.Within(6*patience, "a reply that hangs", `shownAll('.note.need').some(n => n.innerText.includes('@faraway has not replied.'))`)
	r.ReachBack("Go on without it")
	r.Press("Enter")
	r.Eventually("nothing that waits", func() bool { return len(status().GetPending()) == 0 })
	r.Until("nothing on the page either", `!shown('.note.need')`)
}

// TestMessagingRoomCopy writes into the copy of a room on another icebath, which its host answers, and has a host give a room up by hand.
func TestMessagingRoomCopy(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "rooms", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		msgProfiles(r, "reviewer")
		for _, name := range []string{"Shared", "Given up"} {
			ask(r, roomsv1connect.NewRoomsServiceClient(r.Conn).Create, &roomsv1.CreateRequest{Name: name, Members: []*roomsv1.Member{{Profile: "default"}, {Profile: "reviewer"}}})
		}
	}})
	r.Allow("503", "412", "404")
	other := r.msgSecond(t)
	m.Connect(t, other.Conn)
	msgPairUp(r, other, "studio")
	id := map[string]string{}
	for _, room := range msgRooms(r, false) {
		id[room.GetName()] = room.GetId()
	}
	ask(r, roomsv1connect.NewRoomsServiceClient(r.Conn).Share, &roomsv1.ShareRequest{Room: id["Shared"], Peer: "studio"})
	r.Eventually("the copy", func() bool { return len(msgRooms(other, false)) == 1 })
	other.tab = newTab(t)
	other.Size(1440, 900)
	other.Allow("503", "412", "404")
	other.Go(other.LaunchURL(nil))
	other.Until("the window", "document.querySelector('.app .page:not([hidden])')")
	other.Visit("rooms")
	other.msgArrivedAt("the copy on the page", `shown('.composer textarea') && shown('.dh h2').innerText === 'Shared'`)
	m.On("from the other side", say{Text: "Welcome."})
	other.Reach("Message Shared")
	other.Type("Hello from the other side")
	other.Press("Enter")
	other.See("It goes to the host of the room as soon as it is reached.")
	r.Eventually("the message at the host", func() bool {
		for _, e := range ask(r, roomsv1connect.NewRoomsServiceClient(r.Conn).Log, &roomsv1.LogRequest{Room: id["Shared"]}).GetEvents() {
			if e.GetMessage().GetText() == "Hello from the other side" {
				return true
			}
		}
		return false
	})
	other.Within(6*patience, "the answer in the copy", `shownAll('.r-reply').some(e => e.innerText.includes('Welcome.'))`)
	other.Shot("rooms-copy-talk")

	// The new host's ID is what it shows under Who hosts it.
	host := ask(other, roomsv1connect.NewRoomsServiceClient(other.Conn).Capabilities, &roomsv1.CapabilitiesRequest{}).GetAuthority()
	r.Visit("rooms/" + id["Given up"] + "?tab=sharing")
	r.msgArrivedAt("the room", `shown('.dh h2')?.innerText === 'Given up' && shown('.hosting summary')`)
	r.Reach("Who hosts it")
	r.Press("Enter")
	r.Reach("ID of the new host")
	r.Type(host)
	r.Reach("Its turn")
	r.Type("2")
	r.Press("Enter")
	r.msgConfirms("Give the room up?")
	r.Eventually("a room of the other host", func() bool {
		for _, room := range msgRooms(r, false) {
			if room.GetId() == id["Given up"] {
				return !room.GetHere() && room.GetAuthority() == host && room.GetEpoch() == 2
			}
		}
		// A room this icebath neither hosts nor has a copy of leaves the list.
		return true
	})
}

// TestMessagingServerAsks changes, on the pages of this place, settings that let more people or bots at the agent. The server asks in its own words, a no
// changes nothing, and a yes saves it.
func TestMessagingServerAsks(t *testing.T) {
	n := msgIRC(t)
	r := open(t, options{Path: "chat-apps/irc", Prepare: func(r *rig) {
		n.connect(r)
		msgSet(r, "gateway.irc.enabled", "false")
	}})
	r.Allow("400", "412")
	r.msgArrivedAt("the app", `shown('.dh h2')?.innerText === 'IRC'`)
	space := func() { r.Press("Space") }
	yes := func() {
		t.Helper()
		r.Until("the question", inDialog)
		r.Shot("server-asks")
		r.Reach("Turn on")
		r.Press("Enter")
	}

	// The switch of the app among its settings goes through ConfigService. The one at the head of the page goes through GatewayService.Turn.
	r.setting("gateway.irc.enabled")
	r.Until("it on the page of chat apps", `location.pathname.includes('/chat-apps')`)
	r.refusesFirst(space, "?", "The people with access can then give the agent orders in IRC.", func() bool { return value(r, "gateway.irc.enabled") == "false" })
	space()
	yes()
	r.Eventually("a connected app", func() bool { return msgApp(r, "irc").GetState() == gatewayv1.State_STATE_CONNECTED })

	// Who may write.
	r.setting("gateway.access.allow_all_users")
	r.Until("it on the page of people", `location.pathname.includes('/people')`)
	r.refusesFirst(space, "?", "Anyone who finds the bot can then give the agent orders.", func() bool { return value(r, "gateway.access.allow_all_users") == "false" })
	space()
	yes()
	r.has("gateway.access.allow_all_users", "true")

	// What bots may run.
	r.setting("bots.commands")
	r.Until("it on the page of bots", `location.pathname.includes('/bots')`)
	r.Reach("Add a")
	r.Type("stop")
	r.Press("Enter")
	r.Until("the question", inDialog+`?.innerText.includes('Other bots, also those of other servers, can then run this command here.')`)
	r.Press("Escape")
	r.Until("no question", `!`+inDialog)
	r.still()
	if got := value(r, "bots.commands"); strings.Contains(got, "stop") {
		t.Fatalf("A no saved it: %s", got)
	}
}
