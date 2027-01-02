package views

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	accessv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1"
	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	connectorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/connector/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/connector/v1/connectorv1connect"
	messagingv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1/messagingv1connect"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// These states need a second server or a chat account, so stub clients stand in for them.

type stubRooms struct {
	roomsv1connect.RoomsServiceClient
	mu      sync.Mutex
	promote *roomsv1.PromoteRequest
	retry   *roomsv1.RetryRequest
	discard *roomsv1.DiscardRequest
}

func (s *stubRooms) Work(context.Context, *roomsv1.WorkRequest) (*roomsv1.WorkResponse, error) {
	return &roomsv1.WorkResponse{
		Spans: []*roomsv1.Span{{Authority: "install:workshop", Epoch: 1, From: 0}},
		Records: []*roomsv1.Evidence{{
			Authority: "install:workshop", Epoch: 1, Through: 40, Captured: timestamppb.Now(),
			Tasks:  []*roomsv1.EvidenceTask{{Answers: "reviewer", Status: "running", Generation: 1}},
			Limits: []string{"Pending user approvals are excluded."},
		}},
	}, nil
}

func (s *stubRooms) ReplicaState(context.Context, *roomsv1.ReplicaStateRequest) (*roomsv1.ReplicaStateResponse, error) {
	return &roomsv1.ReplicaStateResponse{
		Authority: "install:workshop", Home: "workshop", Url: "https://workshop.example", Known: 42, Kept: 40, Through: "default", Synced: timestamppb.Now(),
		Queued: []*roomsv1.Queued{
			{Id: "a", Op: "rename", OpWords: "A rename", Queued: timestamppb.Now()},
			{Id: "b", Op: "send", OpWords: "A message", Queued: timestamppb.Now(), Error: "The room is disbanded."},
		},
	}, nil
}

func (s *stubRooms) Promote(_ context.Context, r *roomsv1.PromoteRequest) (*roomsv1.PromoteResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.promote = r
	return &roomsv1.PromoteResponse{Epoch: 2, Applied: 1}, nil
}

func (s *stubRooms) Retry(_ context.Context, r *roomsv1.RetryRequest) (*roomsv1.RetryResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retry = r
	return &roomsv1.RetryResponse{}, nil
}

func (s *stubRooms) Discard(_ context.Context, r *roomsv1.DiscardRequest) (*roomsv1.DiscardResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discard = r
	return &roomsv1.DiscardResponse{}, nil
}

type stubConnector struct {
	connectorv1connect.ConnectorServiceClient
}

func (stubConnector) Status(context.Context, *connectorv1.StatusRequest) (*connectorv1.StatusResponse, error) {
	return &connectorv1.StatusResponse{Configured: true, Connected: true, ManagedBy: "connector", Exclusive: true, Apps: []*connectorv1.App{
		{Platform: "telegram", Label: "Telegram", BotUrl: "https://t.me/shared_bot", Limit: 4096, Unit: "utf16", Dialect: "markdown_v2", Edits: true, Threads: true,
			Ops: []string{"send", "edit", "react"}, Accounts: []*connectorv1.Account{{UserId: "42", Name: "Sam", LinkedAt: timestamppb.Now()}}},
		{Platform: "discord", Label: "Discord"},
	}}, nil
}

func (stubConnector) RequestLink(context.Context, *connectorv1.RequestLinkRequest) (*connectorv1.RequestLinkResponse, error) {
	return &connectorv1.RequestLinkResponse{Platform: "discord", Code: "AB12", Command: "/link AB12", BotUrl: "https://discord.example/bot", ExpiresAt: timestamppb.New(time.Now().Add(10 * time.Minute))}, nil
}

func (stubConnector) LinkState(_ context.Context, r *connectorv1.LinkStateRequest) (*connectorv1.LinkStateResponse, error) {
	if r.GetCode() != "AB12" {
		return &connectorv1.LinkStateResponse{State: "refused", Reason: "Unknown code."}, nil
	}
	return &connectorv1.LinkStateResponse{State: "inactive"}, nil
}

type stubMessaging struct {
	messagingv1connect.MessagingServiceClient
	mu    sync.Mutex
	sent  *messagingv1.SendRequest
	react *messagingv1.ReactRequest
}

func (*stubMessaging) Targets(context.Context, *messagingv1.TargetsRequest) (*messagingv1.TargetsResponse, error) {
	return &messagingv1.TargetsResponse{Platforms: []string{"telegram"}, Targets: []*messagingv1.Target{
		{Target: "telegram:7", Platform: "telegram", PlatformTitle: "Telegram", Name: "Ops", Kind: "group"},
		{Target: "telegram:42", Platform: "telegram", PlatformTitle: "Telegram", Name: "Sam", Kind: "dm", Home: true},
	}}, nil
}

func (s *stubMessaging) Send(_ context.Context, r *messagingv1.SendRequest) (*messagingv1.SendResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = r
	return &messagingv1.SendResponse{Target: r.GetTarget(), MessageId: "901", Home: true}, nil
}

func (s *stubMessaging) React(_ context.Context, r *messagingv1.ReactRequest) (*messagingv1.ReactResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.react = r
	return &messagingv1.ReactResponse{Target: r.GetTarget(), MessageId: r.GetMessageId()}, nil
}

func TestQARoomPanels(t *testing.T) {
	profileDir := intgIsolateEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, profileDir, "v2.0")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	rooms, messaging := &stubRooms{}, &stubMessaging{}
	svcs := runtime.Services()
	svcs.Rooms, svcs.Messaging, svcs.Connector = rooms, messaging, stubConnector{}

	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = t.TempDir()
	}
	var mu sync.Mutex
	var notices []string
	onNotice := func(msg string) {
		mu.Lock()
		defer mu.Unlock()
		notices = append(notices, msg)
	}
	noticed := func(msg string) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, n := range notices {
			if n == msg {
				return true
			}
		}
		return false
	}
	render := func(size style.Size, node element.Node) *utility.Harness {
		h := utility.Render(t, component.Col(component.Props{Width: style.Full, Height: style.Full, Padding: style.XY(2, 1)}, node), &utility.Options{Options: app.Options{
			Size: size, Theme: theme.Dark, Capabilities: &app.Capabilities{ColorProfile: app.ProfileTrueColor, MouseSGR: true, UnicodeCore: true},
		}})
		h.Advance(100 * time.Millisecond)
		return h
	}
	click := func(h *utility.Harness, id string) {
		t.Helper()
		h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: id})) > 0 }, 4*time.Second)
		h.Click(h.Get(utility.Query{ID: id}))
		h.Advance(60 * time.Millisecond)
	}
	shot := func(h *utility.Harness, name string) {
		t.Helper()
		f, err := os.Create(filepath.Join(qaDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.Root().Image(image.Pt(10, 20))); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(h *utility.Harness, ok func() bool) {
		t.Helper()
		h.WaitFor(ok, 5*time.Second)
		h.Advance(60 * time.Millisecond)
	}
	has := func(h *utility.Harness, text string) func() bool {
		return func() bool { return len(h.Find(utility.Query{Text: text})) > 0 }
	}

	members := []*roomsv1.Member{{Id: "m1", Profile: "default", Handle: "default"}, {Id: "m2", Peer: "workshop", PeerProfile: "reviewer", Handle: "reviewer", Link: "unavailable", LinkError: "The member's icebath could not be reached."}}
	replica := &roomsv1.Room{Id: "r1", Name: "Field notes", Members: members, Authority: "install:workshop", Epoch: 1, Replica: true, Home: "workshop"}
	pending := &roomsv1.Room{Id: "r2", Name: "Joint review", Members: members, Here: true, Status: &roomsv1.Status{Error: "The disk is full.", Pending: []*roomsv1.Pending{
		{Task: "t1", Member: "m2", Status: "deferred", ReasonWords: "The member's icebath could not be reached.", Retry: true, Discard: true, Generation: 3, Cancels: 1},
		{Task: "prepare:9", Status: "stalled", ReasonWords: "The room could not prepare member replies.", Retry: true},
	}}}

	for _, v := range []struct {
		name string
		size style.Size
	}{{"", style.Size{W: 144, H: 44}}, {"_compact", style.Size{W: 80, H: 24}}} {
		h := render(v.size, roomManageDialog(roomManageProps{Runtime: runtime, Room: replica, OnNotice: onNotice, OnClose: func() {}}))
		shot(h, "panel_replica_members"+v.name+".png")
		click(h, "room-manage-hosting")
		wait(h, has(h, "Synced from workshop"))
		shot(h, "panel_replica_hosting"+v.name+".png")
		if v.name == "" {
			if len(h.Find(utility.Query{ID: "room-manage-sharing"})) > 0 {
				t.Fatal("a copied room must not offer sharing")
			}
			click(h, "room-promote-reason")
			h.Type("Workshop is offline")
			click(h, "room-promote")
			shot(h, "panel_promote_confirm.png")
			click(h, "room-promote-confirm-confirm")
			wait(h, func() bool { return noticed("Room hosted here at epoch 2, queued changes applied: 1") })
			if rooms.promote.GetRoom() != "r1" || rooms.promote.GetReason() != "Workshop is offline" {
				t.Fatalf("promote request: %v", rooms.promote)
			}
		}

		h = render(v.size, roomPendingPanel(roomPendingProps{Runtime: runtime, Room: pending, OnNotice: onNotice}))
		shot(h, "panel_pending"+v.name+".png")
		click(h, "room-retry-t1")
		wait(h, func() bool { rooms.mu.Lock(); defer rooms.mu.Unlock(); return rooms.retry != nil })
		if r := rooms.retry; r.GetTask() != "t1" || r.GetGeneration() != 3 || r.GetCancels() != 1 {
			t.Fatalf("retry request: %v", r)
		}
		click(h, "room-discard-t1")
		click(h, "room-discard-confirm-confirm")
		wait(h, func() bool { rooms.mu.Lock(); defer rooms.mu.Unlock(); return rooms.discard != nil })
		if r := rooms.discard; r.GetTask() != "t1" || r.GetGeneration() != 3 || r.GetCancels() != 1 {
			t.Fatalf("discard request: %v", r)
		}

		props := RoomsViewProps{Runtime: runtime, Viewport: v.size, OnNotice: onNotice, OnNavigate: func(nav.Route) {}}
		h = render(v.size, connectorPanel(props))
		wait(h, has(h, "Telegram"))
		shot(h, "panel_connector"+v.name+".png")
		click(h, "connector-info-telegram")
		wait(h, has(h, "4,096 characters (UTF-16)"))
		wait(h, has(h, "Markdown v2"))
		shot(h, "panel_connector_details"+v.name+".png")
		click(h, "connector-info-close-btn")
		click(h, "connector-link-discord")
		click(h, "connector-link-confirm-confirm")
		wait(h, has(h, "/link AB12"))
		shot(h, "panel_connector_link"+v.name+".png")
		h.Advance(4 * time.Second)
		wait(h, has(h, "Code used or expired"))

		h = render(v.size, chatMessageButton(props))
		click(h, "chatapps-message")
		wait(h, has(h, "Telegram · Sam"))
		click(h, "chat-msg-text")
		h.Type("Deploy done")
		shot(h, "panel_message"+v.name+".png")
		click(h, "chat-msg-submit")
		wait(h, func() bool { return noticed("Sent to telegram:42 (home chat)") })
		if r := messaging.sent; r.GetTarget() != "telegram:42" || r.GetMessage() != "Deploy done" {
			t.Fatalf("send request: %v", r)
		}
		click(h, "chat-msg-mode-reaction")
		click(h, "chat-react-emoji")
		h.Type("thumbsup")
		click(h, "chat-msg-submit")
		wait(h, func() bool { return noticed("Added reaction to message 901 in telegram:42") })
		if r := messaging.react; r.GetMessageId() != "901" || r.GetEmoji() != "thumbsup" {
			t.Fatalf("react request: %v", r)
		}
		mu.Lock()
		notices = nil
		mu.Unlock()
		rooms.retry, rooms.discard = nil, nil
	}
}

func TestRoomHelpersAndBotResendGuard(t *testing.T) {
	// Resolve actor IDs cleanly and never expose raw room.* kinds.
	members := map[string]*roomsv1.Member{
		"m-1": {Id: "m-1", Handle: "reviewer"},
	}
	if got := roomsResolveActor(&roomsv1.Actor{Id: "m-1"}, members, false); got != "@reviewer" {
		t.Errorf("roomsResolveActor member = %q, want @reviewer", got)
	}
	if got := roomsResolveActor(&roomsv1.Actor{Kind: "user"}, members, false); got != "You" {
		t.Errorf("roomsResolveActor user = %q, want You", got)
	}
	if got := roomsResolveActor(nil, members, true); got != "System" {
		t.Errorf("roomsResolveActor system = %q, want System", got)
	}

	// Revoke notice includes settings/links/still/problems.
	rev := roomsFormatRevokeNotice("Sam", &accessv1.RevokeResponse{
		Settings: []string{"telegram.allowlist"},
		Links:    []string{"discord", "slack"},
		Still:    "still allowed via group policy",
		Problems: []string{"discord offline"},
	})
	for _, want := range []string{"Revoked Sam", "removed from telegram.allowlist", "unlinked from discord, slack", "still allowed via group policy", "discord offline"} {
		if !strings.Contains(rev, want) {
			t.Errorf("roomsFormatRevokeNotice = %q, missing %q", rev, want)
		}
	}

	// Bot Resend must NEVER be offered on "ambiguous" or "unknown_outcome".
	if roomsBotCanResend(&botsv1.Message{Id: "m1", Status: "ambiguous"}) {
		t.Error("roomsBotCanResend must be false for ambiguous status")
	}
	if roomsBotCanResend(&botsv1.Message{Id: "m2", Status: "failed", Reason: "unknown_outcome"}) {
		t.Error("roomsBotCanResend must be false for unknown_outcome")
	}
	if !roomsBotCanResend(&botsv1.Message{Id: "m3", Status: "failed", Reason: "timeout"}) {
		t.Error("roomsBotCanResend should be true for failed message with known reason")
	}
	if roomsBotCanResend(&botsv1.Message{Id: "m4", Status: "failed", FromKind: "peer"}) {
		t.Error("roomsBotCanResend must be false for peer messages")
	}

	// Cursor pagination merge deduplicates by ID.
	merged := roomsMergeBotMessages(
		[]*botsv1.Message{{Id: "a"}, {Id: "b"}},
		[]*botsv1.Message{{Id: "b"}, {Id: "c"}},
	)
	if len(merged) != 3 || merged[0].GetId() != "a" || merged[1].GetId() != "b" || merged[2].GetId() != "c" {
		t.Fatalf("roomsMergeBotMessages = %v", merged)
	}

	// Connector specs and bot state prose are plain English.
	if got := roomsFormatLimit(4096, "utf16"); got != "4,096 characters (UTF-16)" {
		t.Errorf("roomsFormatLimit = %q", got)
	}
	if got := roomsFormatDialect("markdown_v2"); got != "Markdown v2" {
		t.Errorf("roomsFormatDialect = %q", got)
	}
	if got := roomsBotChatStateLabel("waiting_clarify"); got != "needs an answer" {
		t.Errorf("roomsBotChatStateLabel = %q", got)
	}
}
