package rooms

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/utility"

	icebath "github.com/lotekrelay/icebath-server/v2"
	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1/peersv1connect"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// apiKey is the API key for the other icebath in a test.
var apiKey = strings.Repeat("0123456789abcdef", 4)

// peerDir is an environment variable. If it is set to a settings folder, this program serves that folder instead of running its tests.
// A process can have only one server, so a test starts this program again as the other icebath.
const peerDir = "ICEBATH_ROOMS_TEST_PEER"

func TestMain(m *testing.M) {
	if dir := os.Getenv(peerDir); dir != "" {
		os.Exit(serve(dir))
	}
	os.Exit(m.Run())
}

// serve runs an icebath on a settings folder until standard input closes. It prints the server's address.
func serve(dir string) int {
	srv, err := icebath.Start(context.Background(), icebath.ServerOptions{Dir: dir, Listen: "127.0.0.1:0"})
	if err != nil {
		fmt.Println("failed:", err)
		return 1
	}
	fmt.Println("address:", srv.Address())
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = srv.Stop()
	return 0
}

// elsewhere starts another icebath on this computer. It returns the server's address, an Env for a client connected to it, and a
// function that kills the server.
func elsewhere(t *testing.T) (string, *kit.Env, func()) {
	t.Helper()
	dir := t.TempDir()
	peer := exec.Command(os.Args[0])
	peer.Env = append(os.Environ(), peerDir+"="+dir, "API_SERVER_KEY="+apiKey)
	input, err := peer.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := peer.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	end := sync.OnceFunc(func() {
		_ = peer.Process.Kill()
		_ = peer.Wait()
	})
	t.Cleanup(func() {
		_ = input.Close()
		over := time.AfterFunc(10*time.Second, end)
		_ = peer.Wait()
		over.Stop()
	})
	address := ""
	for lines := bufio.NewScanner(output); address == "" && lines.Scan(); {
		if said, failed := strings.CutPrefix(lines.Text(), "failed: "); failed {
			t.Fatal(said)
		}
		address, _ = strings.CutPrefix(lines.Text(), "address: ")
	}
	go func() { _, _ = io.Copy(io.Discard, output) }()
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	ctx, stop := context.WithCancel(context.Background())
	client, err := icebath.Local(ctx, dir, icebath.ClientOptions{Label: icebath.Label{Name: "icebath", Kind: icebath.KindTUI}, Answers: true})
	if err != nil {
		stop()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop()
		_ = client.Close()
	})
	return address, kit.NewEnv(ctx, client, t.TempDir(), Views()), end
}

func TestSharing(t *testing.T) {
	address, there, _ := elsewhere(t)
	env := kittest.Start(t, Views()...)
	profiles(t, env, "critic")
	r := made(t, env, "Garden", "default", "critic")
	if _, err := peersv1connect.NewPeersServiceClient(env.Conn()).Save(context.Background(), &peersv1.SaveRequest{
		Peer: &peersv1.Peer{Name: "shed", Url: address}, Key: apiKey,
	}); err != nil {
		t.Fatal(err)
	}

	// Sharing the room with the other icebath.
	w := open(t, env, "share Garden", wide)
	w.see("shed")
	w.see("Not shared")
	w.Press("s")
	w.see("Its users can read the whole log")
	w.Press("y")
	w.see("Stop sharing")
	w.see("Shared")
	w.print("A shared room")

	// The copy on the other icebath. A change made there reaches the host.
	o := open(t, there, "", wide)
	o.see("Garden")
	o.print("The room list on the other icebath")
	o.Press("enter")
	o.see("created the room")
	o.tab("Sharing")
	o.see("Events here")
	o.print("A copy of a room")
	o.Press("h")
	o.see("Host's work")
	o.see("Reported")
	o.print("The host's work")
	o.Press("escape")
	o.gone("Up to event")
	o.tab("Settings")
	o.Press("n")
	o.see("Rename Garden")
	o.Type(" plans")
	o.Press("enter")
	o.until("the name at the host", func() bool { return stateOf(t, env, r.GetId()).GetRoom().GetName() == "Garden plans" })
	o.see("Garden plans")

	// The other icebath takes over the room, and this icebath gives it up.
	o.tab("Sharing")
	o.Press("p")
	o.see("This icebath takes over the room")
	o.write("Reason", "The host moves out.")
	o.print("Taking over a room")
	o.press("Host it here")
	o.until("the room there", func() bool { return stateOf(t, there, r.GetId()).GetRoom().GetHere() })
	o.see("A peer with access to the room")
	taken := stateOf(t, there, r.GetId()).GetRoom()

	w.press("Hand the room over")
	w.see("The other icebath's ID")
	w.write("Installation", taken.GetAuthority())
	w.print("Giving up a room")
	w.Click(w.Get(utility.Query{Role: "button", Label: "Hand it over"}))
	w.until("the room to be elsewhere", func() bool { return !stateOf(t, env, r.GetId()).GetRoom().GetHere() })
	w.tab("Conversation")
	w.see("Another icebath hosts this room")
	w.print("A room after giving it up")
}

func TestUnshare(t *testing.T) {
	address, _, _ := elsewhere(t)
	env := kittest.Start(t, Views()...)
	profiles(t, env, "critic")
	r := made(t, env, "Garden", "default", "critic")
	if _, err := peersv1connect.NewPeersServiceClient(env.Conn()).Save(context.Background(), &peersv1.SaveRequest{
		Peer: &peersv1.Peer{Name: "shed", Url: address}, Key: apiKey,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service(env).Share(context.Background(), &roomsv1.ShareRequest{Room: r.GetId(), Peer: "shed"}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "unshare Garden shed", wide)
	w.see("Shared")
	w.Press("d")
	w.see("Its copy is removed")
	w.Press("y")
	w.see("Not shared")
}

func TestRemoteMember(t *testing.T) {
	address, there, end := elsewhere(t)
	set(t, there, "server.public_url", address)
	answering := make(chan struct{}, 100)
	kittest.Model(t, there, func(kittest.Asked) kittest.Reply {
		answering <- struct{}{}
		return kittest.Reply{Text: strings.Repeat("This takes a while. ", 60), Pause: 300 * time.Millisecond}
	})
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, nil)
	if _, err := peersv1connect.NewPeersServiceClient(env.Conn()).Save(context.Background(), &peersv1.SaveRequest{
		Peer: &peersv1.Peer{Name: "shed", Url: address}, Key: apiKey,
	}); err != nil {
		t.Fatal(err)
	}

	// The form starts with the name and members from the command.
	w := open(t, env, `new "The garden" default`, wide)
	w.see("Move up")
	w.press("Add from a peer")
	w.see("Member from a peer")
	w.Click(w.Get(utility.Query{Role: "combobox", Label: "Peer"}))
	w.pick("option", "shed")
	w.write("Handle", "helper")
	w.print("A member from a peer")
	w.press("Add")
	w.see("@helper")
	w.press("Create the room")
	w.see("created the room The garden")
	w.tab("Members")
	w.see("Reachable")
	w.print("A room with a member elsewhere")

	if testing.Short() {
		t.Skip("The server waits a minute for an unreachable member before it postpones the reply.")
	}
	// The other icebath stops while it is replying in two rooms.
	second, err := service(env).Create(context.Background(), &roomsv1.CreateRequest{Name: "The wall", Members: []*roomsv1.Member{
		{Profile: "default"}, {Peer: "shed", Handle: "helper"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service(env).Send(context.Background(), &roomsv1.SendRequest{Room: second.GetRoom().GetId(), Text: "Hello, @helper"}); err != nil {
		t.Fatal(err)
	}
	w.tab("Conversation")
	w.say("Are you there, @helper")
	for range 2 {
		select {
		case <-answering:
		case <-time.After(20 * time.Second):
			t.Fatal("The member does not reply.")
		}
	}
	w.see("helper is replying")
	end()
	for began := time.Now(); time.Since(began) < 2*time.Minute && !kittest.Shows(w.Harness, "is postponed"); {
		time.Sleep(200 * time.Millisecond)
		w.Advance(200 * time.Millisecond)
	}
	w.see("is postponed")
	w.see("Try again")
	w.print("A postponed reply")
	w.Press("escape")
	w.Press("t")
	w.see("Next: helper.")

	w.env.Open("rooms", "discard The wall helper")
	w.see("The wall")
	w.see("Continue without it")
	w.print("The items waiting in a room")
	w.Press("d")
	w.see("Drop helper's reply?")
	w.Press("y")
	w.see("Nothing is waiting for you.")
	w.tab("Conversation")
	w.see("helper's reply was stopped.")
	w.print("A dropped reply")
}
