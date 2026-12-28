package rooms

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the top page and keeps the pages below it mounted, the same way the program does.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	all := make([]element.Node, len(open))
	for i, p := range open {
		all[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return element.Fragment(all...)
})

// window is a test client with the view open.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

// wide is the default screen size in the tests.
var wide = style.Size{W: 100, H: 30}

// open mounts the view with an argument.
func open(t *testing.T, env *kit.Env, arg string, size style.Size) window {
	t.Helper()
	env.Open("rooms", arg)
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// until waits for a condition and advances the view's clock meanwhile.
func (w window) until(what string, ok func() bool) {
	w.t.Helper()
	for range 800 {
		if ok() {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %s\n%s", what, w.Screen().String())
}

// see waits until a text appears on the screen.
func (w window) see(want string) {
	w.t.Helper()
	w.until("the text "+want, func() bool { return kittest.Shows(w.Harness, want) })
}

// gone waits until a text disappears from the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until("the text to disappear: "+want, func() bool { return !kittest.Shows(w.Harness, want) })
}

// print logs the screen.
func (w window) print(what string) {
	w.t.Helper()
	w.t.Log(what + "\n" + w.Screen().String())
}

// clear waits for the toasts to close, because they can cover other elements. It moves the mouse away first, because a toast stays
// open under the pointer.
func (w window) clear() {
	w.MoveMouse(style.Point{})
	w.Advance(20 * time.Second)
}

// press clicks the last button with a label.
func (w window) press(label string) {
	w.t.Helper()
	w.clear()
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// pick clicks the first option or row with a text.
func (w window) pick(role, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: role, Text: text})
	if len(found) == 0 {
		w.t.Fatalf("there is no %s %q\n%s", role, text, w.Screen().String())
	}
	w.Click(found[0])
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.clear()
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types a text into the field with a label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
	w.Type(text)
}

// say sends a message to the open room.
func (w window) say(text string) {
	w.t.Helper()
	w.Click(w.Get(utility.Query{ID: fieldID}))
	w.Type(text)
	w.Press("enter")
}

// profiles creates profiles that can join a room with the default profile. They use the default profile's model.
func profiles(t *testing.T, env *kit.Env, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := profilev1connect.NewProfileServiceClient(env.Conn()).Create(context.Background(), &profilev1.CreateRequest{
			Name: name, Clone: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// set changes a server setting.
func set(t *testing.T, env *kit.Env, key, value string) {
	t.Helper()
	if _, err := configv1connect.NewConfigServiceClient(env.Conn()).Set(context.Background(), &configv1.SetRequest{Key: key, Value: value}); err != nil {
		t.Fatal(err)
	}
}

// made creates a room without using the view.
func made(t *testing.T, env *kit.Env, name string, members ...string) *roomsv1.Room {
	t.Helper()
	request := &roomsv1.CreateRequest{Name: name}
	for _, m := range members {
		request.Members = append(request.Members, &roomsv1.Member{Profile: m})
	}
	answer, err := service(env).Create(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	return answer.GetRoom()
}

// stateOf returns the server's state for a room.
func stateOf(t *testing.T, env *kit.Env, id string) *roomsv1.StateResponse {
	t.Helper()
	answer, err := service(env).State(context.Background(), &roomsv1.StateRequest{Room: id, Disbanded: true})
	if err != nil {
		t.Fatal(err)
	}
	return answer
}

func TestParse(t *testing.T) {
	for arg, want := range map[string]place{
		"":                   {Tab: tabRooms},
		"list":               {Tab: tabRooms},
		"list --all 3":       {Page: pagePaged, Tab: tabRooms, All: true, Nth: 3},
		"limits":             {Tab: tabLimits},
		"peers":              {Tab: tabPeers},
		"peers Garden":       {Page: pageRoom, Tab: tabSharing, Ref: "Garden"},
		"show The garden":    {Page: pageRoom, Tab: tabTalk, Ref: "The garden"},
		"APPROVE Garden ada": {Page: pageRoom, Tab: tabWork, Ref: "Garden ada"},
		"new Garden a b":     {Page: pageNew, Ref: "Garden a b"},
		"The garden":         {Page: pageRoom, Tab: tabTalk, Ref: "The garden"},
	} {
		if got := parse(arg); got != want {
			t.Errorf("parse(%q) = %+v, want %+v", arg, got, want)
		}
	}
	if got := words(`"The garden" a 'b c'`); !slices.Equal(got, []string{"The garden", "a", "b c"}) {
		t.Errorf("words = %q", got)
	}
	listed := []*roomsv1.Room{{Id: "1", Name: "Garden"}, {Id: "2", Name: "Garden 5"}, {Id: "3", Name: "Twin"}, {Id: "4", Name: "Twin"}}
	for ref, want := range map[string]string{"garden 5": "2", "garden 7": "1", "3": "3", "twin": ""} {
		if room, _ := named(listed, words(ref)); room.GetId() != want {
			t.Errorf("named(%q) = %q, want %q", ref, room.GetId(), want)
		}
	}
}

func TestRoom(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, func(a kittest.Asked) kittest.Reply { return kittest.Reply{Text: "Roses need **sun** and water."} })
	profiles(t, env, "critic", "gardener")
	w := open(t, env, "", wide)
	w.see("There are no rooms yet")
	w.print("No rooms")

	// A new room with two profiles.
	w.Press("a")
	w.see("There are no members yet")
	w.see("A room has 2 to 6 members")
	w.write("Name", "Garden")
	w.press("Create the room")
	w.see("member")
	w.print("A room without members is refused")
	for _, name := range []string{"default", "critic"} {
		w.press("Add a profile")
		w.see("Profile to add")
		w.see("gardener")
		w.pick("option", name)
		w.gone("Profile to add")
	}
	w.print("Two members")
	w.press("Create the room")
	w.see("created the room Garden")
	w.print("A new room")

	// A question and the members' replies.
	w.Click(w.Get(utility.Query{ID: fieldID}))
	w.Type("What do roses need, @cri")
	w.see("@critic")
	w.print("A member is mentioned")
	w.Press("tab")
	w.Type("?")
	w.Press("enter")
	w.see("What do roses need, @critic ?")
	w.see("Roses need sun and water.")
	w.print("A reply")
	w.Press("escape")
	w.Press("v")
	w.see("starts a reply")
	w.print("Every step")
	w.Press("v")
	w.gone("starts a reply")
	w.Press("up")
	w.Press("enter")
	w.see("Log entry")
	w.print("An event")
	w.env.Back()

	// The members, and adding another member.
	w.until("the replies to end", func() bool { return !stateOf(t, env, "Garden").GetRoom().GetStatus().GetWorking() })
	w.tab("Members")
	w.see("@critic")
	w.print("Members")
	w.Press("e")
	w.see("You can change the members while no reply is running")
	w.press("Add a profile")
	w.see("Already a member")
	w.pick("option", "gardener")
	w.gone("Profile to add")
	w.print("One more member")
	w.press("Save")
	w.until("three members", func() bool { return len(stateOf(t, env, "Garden").GetRoom().GetMembers()) == 3 })

	// The settings.
	w.tab("Settings")
	w.see("No purpose is set")
	w.Press("e")
	w.see("The room's purpose")
	w.write("Purpose", "Plan the garden.")
	w.print("Editing the settings")
	w.press("Save")
	w.until("the purpose", func() bool { return stateOf(t, env, "Garden").GetSettings().GetPurpose() == "Plan the garden." })
	w.gone("Changes take effect with the next message.")
	w.see("Plan the garden.")
	w.print("Settings")
	id := stateOf(t, env, "Garden").GetRoom().GetId()
	w.Press("n")
	w.see("Rename Garden")
	w.Type(" plans")
	w.Press("enter")
	w.until("the new name", func() bool { return stateOf(t, env, id).GetRoom().GetName() == "Garden plans" })
	w.see("Garden plans")

	// Disbanding the room.
	w.gone("Rename Garden")
	w.Press("d")
	w.see("for good?")
	w.Press("y")
	w.see("Disbanded")
	w.tab("Conversation")
	w.see("The room was disbanded")
	w.print("A disbanded room")

	w.env.Open("rooms", "list --all")
	w.see("Hide disbanded rooms")
	w.see("Garden plans")
	w.see("Disbanded")
	w.print("The list with disbanded rooms")
	w.Press("i")
	w.see("This is everything the server knows")
	w.env.Back()
	w.env.Open("rooms", "list --all 2")
	w.see("There are no rooms on this page.")
	w.Press("[")
	w.see("Garden plans")
	w.print("The paged room list")
	w.env.Open("rooms", "limits")
	w.see("One file")
	w.print("Limits")
	w.env.Open("rooms", "peers")
	w.see("This profile has no peers")
	w.print("Peers")
	w.env.Open("rooms", "nothing like it")
	w.see("No room has the ID or name")
	w.print("A room that does not exist")
}

func TestFiles(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, nil)
	profiles(t, env, "critic")
	made(t, env, "Garden", "default", "critic")
	if err := os.Mkdir(filepath.Join(env.Folder, "saved"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"plan.txt", "other.txt"} {
		if err := os.WriteFile(filepath.Join(env.Folder, name), []byte("Roses by the wall."), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := open(t, env, "files Garden", wide)
	w.see("No message in this room includes a file")
	for _, name := range []string{"plan.txt", "other.txt"} {
		w.press("Upload a file")
		w.see("File for the room")
		w.see(name)
		w.pick("option", name)
		w.press("Choose")
		w.until("the upload", func() bool { return len(w.Find(utility.Query{Role: "button", Label: "Choose"})) == 0 })
		w.see("Waiting for a message")
		w.until("the row", func() bool { return len(w.Find(utility.Query{Role: "row", Text: name})) > 0 })
	}
	w.see("Attached")
	w.print("Two uploaded files")

	// Withdrawing an upload.
	w.pick("row", "other.txt")
	w.Press("d")
	w.see("No message includes it")
	w.Press("y")
	w.until("one upload", func() bool {
		return len(w.Find(utility.Query{Text: "Delete"})) == 0 && !kittest.Shows(w.Harness, "other.txt")
	})

	w.tab("Conversation")
	w.see("plan.txt")
	w.print("A file is attached")
	w.say("Here is the plan.")
	w.see("Files: plan.txt")
	w.print("A message with a file")
	w.tab("Files")
	w.see("Save on this computer")
	w.print("The room's files")
	w.press("Save on this computer")
	w.see("Save in")
	w.see("saved")
	w.pick("option", "saved")
	w.press("Choose")
	w.until("the file on this computer", func() bool {
		kept, err := os.ReadFile(filepath.Join(env.Folder, "saved", "plan.txt"))
		return err == nil && string(kept) == "Roses by the wall."
	})
}

func TestApproval(t *testing.T) {
	env := kittest.Start(t, Views()...)
	victim := filepath.Join(t.TempDir(), "nothing-here")
	kittest.Model(t, env, func(a kittest.Asked) kittest.Reply {
		if role, _ := a.Last(); role == "tool" {
			return kittest.Reply{Text: "Then I leave it alone."}
		}
		return kittest.Reply{Tool: "terminal", Args: `{"command":"rm -rf ` + victim + `"}`}
	})
	profiles(t, env, "critic")
	made(t, env, "Garden", "default", "critic")
	w := open(t, env, "Garden", wide)
	w.see("created the room")
	w.say("Clean up, @critic")
	w.see("asks to run a command")
	w.print("A member asks for approval")
	w.Resize(style.Size{W: 80, H: 22})
	w.see("Do not allow")
	w.print("The same in a small terminal")
	w.Resize(wide)
	w.tab("Work")
	w.see("Waiting for you")
	w.print("A room's work")
	w.Press("n")
	w.tab("Conversation")
	w.see("Then I leave it alone.")
	w.print("After the answer")
	w.tab("Work")
	w.Press("h")
	w.see("Reported work")
	w.print("Hosts")
}

func TestContinue(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, nil)
	profiles(t, env, "critic")
	set(t, env, "rooms.discussion.max_messages", "1")
	r := made(t, env, "Garden", "default", "critic")
	w := open(t, env, "Garden", wide)
	w.see("created the room")
	w.say("Talk to each other.")
	w.see("The discussion is paused at its limit. It can continue 5 more times.")
	w.print("A discussion at its limit")
	w.Press("escape")
	w.Press("c")
	w.see("The discussion continues for the")
	w.Press("x")
	w.until("the end of the work", func() bool { return !stateOf(t, env, r.GetId()).GetRoom().GetStatus().GetWorking() })
	w.print("A discussion that continued and was stopped")
}

func TestEarlier(t *testing.T) {
	env := kittest.Start(t, Views()...)
	profiles(t, env, "critic")
	r := made(t, env, "Garden", "default", "critic")
	for i := range newestEvents + 20 {
		name := "Garden " + strings.Repeat("i", i%7+1)
		if _, err := service(env).Rename(context.Background(), &roomsv1.RenameRequest{Room: r.GetId(), Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	w := open(t, env, r.GetId(), wide)
	w.see("renamed the room")
	if kittest.Shows(w.Harness, "created the room") {
		t.Fatal("The conversation does not start at its end.")
	}
	w.Press("escape")
	w.Press("home")
	w.Advance(time.Second)
	w.until("the earlier events", func() bool {
		w.Press("home")
		return kittest.Shows(w.Harness, "created the room")
	})
	w.print("The start of the log")
}
