package views

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	messagingv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func TestSplitBoardChatTarget(t *testing.T) {
	cases := []struct {
		app, rest  string
		chat, thrd string
	}{
		{"telegram", "-100123:42", "-100123", "42"},
		{"telegram", "-100123", "-100123", ""},
		{"discord", "111222:333444", "111222", "333444"},
		{"slack", "C123:1700000.001", "C123", "1700000.001"},
		{"matrix", "!room:matrix.org", "!room:matrix.org", ""},
		{"matrix", "!room:matrix.org:$evt1", "!room:matrix.org", "$evt1"},
		{"teams", "19:abc@thread.v2", "19:abc@thread.v2", ""},
		{"teams", "19:abc@thread.v2:1700000000000", "19:abc@thread.v2", "1700000000000"},
		{"photon", "chat:with:colon", "chat:with:colon", ""},
		{"raft", "peer:1", "peer:1", ""},
	}
	for _, tc := range cases {
		chat, thrd := splitBoardChatTarget(tc.app, tc.rest)
		if chat != tc.chat || thrd != tc.thrd {
			t.Errorf("splitBoardChatTarget(%q, %q) = (%q, %q), want (%q, %q)", tc.app, tc.rest, chat, thrd, tc.chat, tc.thrd)
		}
	}
}

type stubKanbanSub struct {
	kanbanv1connect.KanbanServiceClient
	mu  sync.Mutex
	sub *kanbanv1.SubscribeRequest
}

func (s *stubKanbanSub) Subscribe(_ context.Context, r *kanbanv1.SubscribeRequest) (*kanbanv1.SubscriptionsResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sub = r
	return &kanbanv1.SubscriptionsResponse{Message: "Subscribed"}, nil
}

func TestBoardSubFormSplitsThreadedTarget(t *testing.T) {
	home := t.TempDir()
	for k, sub := range map[string]string{
		"HOME": "home", "ICEBATH_HOME": "icebath", "XDG_CONFIG_HOME": "config",
		"XDG_DATA_HOME": "data", "XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache",
	} {
		t.Setenv(k, filepath.Join(home, sub))
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", home)
	t.Setenv("BROWSER", "true")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	t.Setenv("NO_PROXY", "127.0.0.1,localhost,::1")

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	stub := &stubKanbanSub{}
	runtime.Services().Kanban = stub
	chats := &messagingv1.TargetsResponse{
		Platforms: []string{"telegram"},
		Targets: []*messagingv1.Target{
			{Target: "telegram:-100123:42", Platform: "telegram", Name: "Release thread", Kind: "thread"},
		},
	}

	root := component.ToastProvider(component.ToastProviderProps{},
		component.Box(component.Props{Width: style.Full, Height: style.Full},
			boardSubForm(boardSubFormProps{
				boardSectionProps: boardSectionProps{
					Runtime:  runtime,
					Board:    "main",
					OnNotice: func(string) {},
				},
				For:     "T-1",
				Name:    "T-1",
				Chats:   chats,
				OnClose: func() {},
				OnSaved: func() {},
			}),
		),
	)
	h := utility.Render(t, root, &utility.Options{
		Options: app.Options{Size: style.Size{W: 120, H: 36}, Theme: theme.Dark},
	})
	h.Advance(100 * time.Millisecond)

	h.Click(h.Get(utility.Query{ID: "kb-sub-kind-chat"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "kb-sub-chat"})) > 0 }, 5*time.Second)
	h.Click(h.Get(utility.Query{ID: "kb-sub-chat"}))
	h.Type("-100123:42")
	h.Advance(100 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "kb-sub-save"}))
	h.WaitFor(func() bool {
		stub.mu.Lock()
		defer stub.mu.Unlock()
		return stub.sub != nil
	}, 5*time.Second)

	stub.mu.Lock()
	got := stub.sub
	stub.mu.Unlock()
	if got.GetApp() != "telegram" || got.GetChat() != "-100123" || got.GetThread() != "42" || got.GetKind() != "thread" {
		t.Fatalf("SubscribeRequest = app=%q chat=%q thread=%q kind=%q, want telegram / -100123 / 42 / thread",
			got.GetApp(), got.GetChat(), got.GetThread(), got.GetKind())
	}
}
