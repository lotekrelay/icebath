package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func renderRooms(t *testing.T, runtime *rt.Runtime, size style.Size) *utility.Harness {
	t.Helper()
	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  size,
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile: app.ProfileTrueColor,
				MouseSGR:     true,
				UnicodeCore:  true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)
	return h
}

func waitText(t *testing.T, h *utility.Harness, text string) {
	t.Helper()
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: text})) > 0 }, 10*time.Second)
	h.Advance(60 * time.Millisecond)
}

// waitNotice waits for a toast and lets it expire so it does not cover the next button.
func waitNotice(t *testing.T, h *utility.Harness, text string) {
	t.Helper()
	waitText(t, h, text)
	h.Advance(5 * time.Second)
}

func typeInto(t *testing.T, h *utility.Harness, id, text string) {
	t.Helper()
	clickID(t, h, id)
	h.Press("end")
	h.Press("ctrl+u")
	h.Type(text)
	h.Advance(30 * time.Millisecond)
}

func openPalette(t *testing.T, h *utility.Harness, name string) {
	t.Helper()
	clickID(t, h, "hdr-search")
	h.Type(name)
	h.Press("enter")
	h.Advance(150 * time.Millisecond)
}

func TestQARooms(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	svcs := runtime.Services()
	for _, name := range []string{"reviewer", "writer"} {
		if _, err := svcs.Profiles.Create(ctx, &profilev1.CreateRequest{Name: name}); err != nil {
			t.Fatalf("create profile %s: %v", name, err)
		}
	}
	if _, err := svcs.Peers.Save(ctx, &peersv1.SaveRequest{Peer: &peersv1.Peer{Name: "workshop", Url: "http://127.0.0.1:9", Note: "Build machine"}, Key: strings.Repeat("k", 40)}); err != nil {
		t.Fatalf("save peer: %v", err)
	}

	h := renderRooms(t, runtime, style.Size{W: 144, H: 44})
	openPalette(t, h, "Rooms")
	waitText(t, h, "No rooms yet")

	// Create (default and reviewer are preselected in the profile MultiSelect)
	clickID(t, h, "room-new-head")
	waitText(t, h, "Peer members (optional)")
	typeInto(t, h, "room-new-name", "Design review")
	savePNG(t, h, qaDir, "rooms_01_create.png")
	clickID(t, h, "room-new-submit")
	waitText(t, h, "Design review")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "room-manage-btn"})) > 0 }, 10*time.Second)
	h.Advance(5 * time.Second)
	listed, err := svcs.Rooms.List(ctx, &roomsv1.ListRequest{})
	if err != nil || len(listed.GetRooms()) != 1 {
		t.Fatalf("list rooms: %v %v", listed, err)
	}
	roomID := listed.GetRooms()[0].GetId()

	// Members: add one, rename its handle, save
	clickID(t, h, "room-manage-btn")
	waitText(t, h, "Add profile...")
	savePNG(t, h, qaDir, "rooms_02_members.png")
	clickID(t, h, "room-seat-add")
	h.Press("enter")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "room-seat-handle-2"})) > 0 }, 5*time.Second)
	typeInto(t, h, "room-seat-handle-2", "scribe")
	clickID(t, h, "room-seat-up-2")
	clickID(t, h, "room-seats-save")
	waitNotice(t, h, "Saved room members")
	savePNG(t, h, qaDir, "rooms_03_members_saved.png")
	state, err := svcs.Rooms.State(ctx, &roomsv1.StateRequest{Room: roomID})
	if err != nil || len(state.GetRoom().GetMembers()) != 3 || state.GetRoom().GetMembers()[1].GetHandle() != "scribe" {
		t.Fatalf("members not saved: %v %v", state.GetRoom().GetMembers(), err)
	}

	// Settings: rename and configure
	clickID(t, h, "room-manage-settings")
	typeInto(t, h, "room-set-name", "Storage review")
	typeInto(t, h, "room-set-purpose", "Review the storage design")
	typeInto(t, h, "room-set-notes", "Target is SQLite")
	clickID(t, h, "room-routing-lead")
	savePNG(t, h, qaDir, "rooms_04_settings.png")
	clickID(t, h, "room-set-save")
	waitNotice(t, h, "Saved room settings")
	state, err = svcs.Rooms.State(ctx, &roomsv1.StateRequest{Room: roomID})
	if err != nil || state.GetRoom().GetName() != "Storage review" || state.GetSettings().GetRouting() != "lead" || state.GetSettings().GetPurpose() == "" {
		t.Fatalf("settings not saved: %v %v", state, err)
	}

	// Sharing with a peer
	clickID(t, h, "room-manage-sharing")
	clickID(t, h, "room-share-workshop")
	savePNG(t, h, qaDir, "rooms_05_share_confirm.png")
	clickID(t, h, "room-share-confirm-confirm")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "room-unshare-workshop"})) > 0 }, 10*time.Second)
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "rooms_06_shared.png")
	clickID(t, h, "room-unshare-workshop")
	clickID(t, h, "room-unshare-confirm-confirm")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "room-unshare-workshop"})) == 0 }, 10*time.Second)

	time.Sleep(300 * time.Millisecond)
	h.Advance(100 * time.Millisecond)
	h.Advance(5 * time.Second)

	// Hosting
	clickID(t, h, "room-manage-hosting")
	waitText(t, h, "Hosted on this server")
	savePNG(t, h, qaDir, "rooms_07_hosting.png")
	clickID(t, h, "room-manage-files")
	waitText(t, h, "No files yet")
	clickID(t, h, "room-manage-done")

	// Attach, withdraw, attach again, send
	src := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(src, []byte("quarterly numbers\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		clickID(t, h, "room-attach-btn")
		if i == 0 {
			typeInto(t, h, "room-attach-path", src+".missing")
			clickID(t, h, "room-attach-submit")
			waitText(t, h, "No file was found at")
			savePNG(t, h, qaDir, "rooms_08_attach_error.png")
		}
		typeInto(t, h, "room-attach-path", src)
		clickID(t, h, "room-attach-submit")
		waitText(t, h, "Attached: report.txt")
		if i == 0 {
			clickID(t, h, "room-send-input")
			savePNG(t, h, qaDir, "rooms_09_attached.png")
			h.Click(h.Find(utility.Query{Text: "Remove"})[0])
			h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Attached: report.txt"})) == 0 }, 10*time.Second)
		}
	}
	typeInto(t, h, "room-send-input", "Please read this")
	clickID(t, h, "room-send-btn")
	waitText(t, h, "Please read this")
	time.Sleep(2 * time.Second)
	h.Advance(200 * time.Millisecond)
	savePNG(t, h, qaDir, "rooms_10_timeline.png")

	// Download
	clickID(t, h, "room-manage-btn")
	clickID(t, h, "room-manage-files")
	dst := t.TempDir()
	typeInto(t, h, "room-files-folder", dst)
	savePNG(t, h, qaDir, "rooms_11_files.png")
	clickID(t, h, "room-file-get-0")
	waitNotice(t, h, "Saved "+dst)
	if got, err := os.ReadFile(filepath.Join(dst, "report.txt")); err != nil || string(got) != "quarterly numbers\n" {
		t.Fatalf("downloaded file: %q %v", got, err)
	}
	clickID(t, h, "room-manage-done")

	// Earlier events: longer than one page, reopened so the follow starts at its tail
	for i := range 130 {
		if _, err := svcs.Rooms.Rename(ctx, &roomsv1.RenameRequest{Room: roomID, Name: "Storage review " + string(rune('a'+i%26))}); err != nil {
			t.Fatalf("rename: %v", err)
		}
	}
	small := renderRooms(t, runtime, style.Size{W: 80, H: 24})
	openPalette(t, small, "Rooms")
	waitText(t, small, "Load earlier")
	savePNG(t, small, qaDir, "rooms_12_compact.png")
	earlier := small.Get(utility.Query{ID: "room-earlier"})
	small.Act(func() { earlier.ScrollIntoView(style.Start) })
	small.Advance(60 * time.Millisecond)
	savePNG(t, small, qaDir, "rooms_12_compact_earlier.png")
	clickID(t, small, "room-earlier")
	waitText(t, small, `Created room "Design review"`)
	for _, sec := range []string{"members", "settings", "files", "sharing", "hosting"} {
		if sec == "members" {
			clickID(t, small, "room-manage-btn")
		}
		clickID(t, small, "room-manage-"+sec)
		small.Advance(200 * time.Millisecond)
		time.Sleep(200 * time.Millisecond)
		small.Advance(100 * time.Millisecond)
		savePNG(t, small, qaDir, "rooms_13_compact_"+sec+".png")
	}

	// Yield to another host
	clickID(t, h, "room-manage-btn")
	clickID(t, h, "room-manage-hosting")
	typeInto(t, h, "room-demote-id", "other-installation")
	typeInto(t, h, "room-demote-epoch", "2")
	clickID(t, h, "room-demote")
	savePNG(t, h, qaDir, "rooms_14_yield_confirm.png")
	clickID(t, h, "room-demote-confirm-confirm")
	waitNotice(t, h, "Yielded room to other-installation")
	savePNG(t, h, qaDir, "rooms_15_yielded.png")
}

func TestQARoomsDisbanded(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	if _, err := runtime.Services().Profiles.Create(ctx, &profilev1.CreateRequest{Name: "reviewer"}); err != nil {
		t.Fatalf("create profile: %v", err)
	}
	rooms := runtime.Services().Rooms
	create := func(name string) string {
		t.Helper()
		resp, err := rooms.Create(ctx, &roomsv1.CreateRequest{Name: name, Members: []*roomsv1.Member{{Profile: "default"}, {Profile: "reviewer"}}})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return resp.GetRoom().GetId()
	}
	_ = create("Old project")

	h := renderRooms(t, runtime, style.Size{W: 144, H: 44})
	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	openPalette(t, h, "Rooms")
	waitText(t, h, `Created room "Old project"`)
	if has("rooms-disbanded") {
		t.Fatal("Show disbanded is offered without a disbanded room")
	}
	clickID(t, h, "room-disband-btn")
	clickID(t, h, "rooms-disband-confirm-confirm")
	waitText(t, h, "No rooms yet")
	h.Advance(5 * time.Second)
	savePNG(t, h, qaDir, "rooms_20_disbanded_hidden.png")
	clickID(t, h, "rooms-disbanded")
	waitText(t, h, `Created room "Old project"`)
	waitText(t, h, "Room disbanded")
	waitText(t, h, "Its log is read-only")

	live := create("New project")
	_ = live
	waitText(t, h, "New project")
	h.WaitFor(func() bool { return has("room-compact-picker") }, 10*time.Second)
	h.Advance(80 * time.Millisecond)
	clickID(t, h, "room-compact-picker")
	waitText(t, h, "Old project (disbanded)")
	oldOpts := h.Find(utility.Query{Text: "Old project (disbanded)"})
	h.Click(oldOpts[len(oldOpts)-1])
	h.Advance(80 * time.Millisecond)
	waitText(t, h, "Its log is read-only")
	savePNG(t, h, qaDir, "rooms_21_disbanded_log.png")
	for _, id := range []string{"room-send-input", "room-attach-btn", "room-disband-btn"} {
		if has(id) {
			t.Fatalf("%s is offered in a disbanded room", id)
		}
	}
	// Disbanded rooms allow read-only Manage (Files, Members, Replication).
	if !has("room-manage-btn") {
		t.Fatal("Manage must remain available in a disbanded room for read-only inspection and file downloads")
	}
	clickID(t, h, "room-manage-btn")
	waitText(t, h, "Disbanded room")
	if has("room-manage-sharing") || has("room-seats-save") || has("room-seat-add") {
		t.Fatal("mutating controls must be hidden in disbanded room manage dialog")
	}
	clickID(t, h, "room-manage-files")
	waitText(t, h, "No files yet")
	clickID(t, h, "room-manage-done")
	clickID(t, h, "room-compact-picker")
	waitText(t, h, "New project")
	np := h.Find(utility.Query{Text: "New project"})
	h.Click(np[len(np)-1])
	h.Advance(80 * time.Millisecond)
	h.WaitFor(func() bool { return has("room-send-input") }, 10*time.Second)
	clickID(t, h, "rooms-disbanded")
	h.WaitFor(func() bool { return !has("room-compact-picker") || len(h.Find(utility.Query{Text: "Old project (disbanded)"})) == 0 }, 5*time.Second)
	savePNG(t, h, qaDir, "rooms_22_live.png")

	h = renderRooms(t, runtime, style.Size{W: 80, H: 24})
	openPalette(t, h, "Rooms")
	waitText(t, h, `Created room "New project"`)
	savePNG(t, h, qaDir, "rooms_23_compact_live.png")
	clickID(t, h, "rooms-disbanded")
	clickID(t, h, "room-compact-picker")
	waitText(t, h, "Old project (disbanded)")
	h.Press("down")
	h.Press("enter")
	waitText(t, h, "Its log is read-only")
	savePNG(t, h, qaDir, "rooms_24_compact_disbanded.png")
}

func TestQARoomsChatApps(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	for _, v := range []struct {
		name string
		size style.Size
	}{{"", style.Size{W: 144, H: 44}}, {"_compact", style.Size{W: 80, H: 24}}} {
		h := renderRooms(t, runtime, v.size)
		openPalette(t, h, "Chat apps")
		waitText(t, h, "Shared bot gateway")
		savePNG(t, h, qaDir, "chatapps_01"+v.name+".png")
		clickID(t, h, "chatapps-message")
		h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Loading chats..."})) == 0 }, 20*time.Second)
		h.Advance(60 * time.Millisecond)
		savePNG(t, h, qaDir, "chatapps_02_message"+v.name+".png")
		typeInto(t, h, "chat-msg-typed", "telegram:42")
		typeInto(t, h, "chat-msg-text", "Hello")
		clickID(t, h, "chat-msg-submit")
		h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Sending..."})) == 0 }, 20*time.Second)
		savePNG(t, h, qaDir, "chatapps_03_refused"+v.name+".png")
		clickID(t, h, "chat-msg-mode-reaction")
		typeInto(t, h, "chat-react-emoji", "👍")
		clickID(t, h, "chat-msg-submit")
		h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Sending..."})) == 0 }, 20*time.Second)
		savePNG(t, h, qaDir, "chatapps_04_reaction"+v.name+".png")
	}
}
