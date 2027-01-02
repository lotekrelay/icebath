package engines

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

type stubSessions struct {
	sessionsv1connect.SessionServiceClient
	mu        sync.Mutex
	lost      []*sessionsv1.Admission
	discarded *sessionsv1.DiscardRequest
}

func (s *stubSessions) Recap(context.Context, *sessionsv1.RecapRequest) (*sessionsv1.RecapResponse, error) {
	return &sessionsv1.RecapResponse{UserTurns: 2, AssistantTurns: 1}, nil
}

func (s *stubSessions) List(_ context.Context, r *sessionsv1.ListRequest) (*sessionsv1.ListResponse, error) {
	id := "sess-1"
	if ids := r.GetFilter().GetIds(); len(ids) > 0 {
		id = ids[0]
	}
	return &sessionsv1.ListResponse{Sessions: []*sessionsv1.Session{{
		Id: id, Title: "Migration check", Status: "interrupted",
	}}}, nil
}

func (s *stubSessions) Lost(_ context.Context, r *sessionsv1.LostRequest) (*sessionsv1.LostResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &sessionsv1.LostResponse{SessionId: r.GetSession(), Admissions: s.lost}, nil
}

func (s *stubSessions) Discard(_ context.Context, r *sessionsv1.DiscardRequest) (*sessionsv1.DiscardResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discarded = r
	var ids []string
	for _, ad := range s.lost {
		ids = append(ids, ad.GetId())
	}
	s.lost = nil
	return &sessionsv1.DiscardResponse{SessionId: r.GetSession(), Discarded: ids}, nil
}

func TestSessionDetailsLostDiscard(t *testing.T) {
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

	var continued bool
	renderDialog := func(stub *stubSessions) *utility.Harness {
		runtime.Services().Sessions = stub
		root := component.ToastProvider(component.ToastProviderProps{},
			component.Box(component.Props{Width: style.Full, Height: style.Full},
				SessionDetailsDialog(SessionDetailsDialogProps{
					Runtime:    runtime,
					Session:    &sessionsv1.Session{Id: "sess-1", Title: "Migration check"},
					OnClose:    func() {},
					OnOpen:     func(string) {},
					OnContinue: func(string) { continued = true },
				}),
			),
		)
		return utility.Render(t, root, &utility.Options{
			Options: app.Options{Size: style.Size{W: 120, H: 36}, Theme: theme.Dark},
		})
	}

	// Interrupted session with zero lost admissions hides Discard.
	hEmpty := renderDialog(&stubSessions{})
	hEmpty.WaitFor(func() bool { return len(hEmpty.Find(utility.Query{Text: "2 user"})) > 0 }, 5*time.Second)
	if len(hEmpty.Find(utility.Query{ID: "sess-details-discard"})) > 0 {
		t.Fatal("Discard shown when Lost returned zero admissions")
	}

	// Interrupted session with a lost admission shows details and discards on confirm.
	stub := &stubSessions{
		lost: []*sessionsv1.Admission{{
			Id:      "ad-1",
			Text:    "Finish the migration script",
			Started: timestamppb.Now(),
		}},
	}
	h := renderDialog(stub)
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "sess-details-discard"})) > 0 }, 5*time.Second)
	if len(h.Find(utility.Query{Text: "1 interrupted turn waiting"})) == 0 {
		t.Fatal("missing lost-turn summary")
	}
	if len(h.Find(utility.Query{Text: "Finish the migration script"})) == 0 {
		t.Fatal("missing lost-turn prompt snippet")
	}
	h.Click(h.Get(utility.Query{ID: "sess-details-continue"}))
	if !continued {
		t.Fatal("Continue button did not fire OnContinue")
	}
	h.Click(h.Get(utility.Query{ID: "sess-details-discard"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "sess-discard-confirm-confirm"})) > 0 }, 5*time.Second)
	h.Click(h.Get(utility.Query{ID: "sess-discard-confirm-confirm"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Discarded 1 interrupted turn"})) > 0 }, 5*time.Second)
	if len(h.Find(utility.Query{ID: "sess-details-discard"})) > 0 {
		t.Fatal("Discard button remained after discarding")
	}
	stub.mu.Lock()
	got := stub.discarded
	stub.mu.Unlock()
	if got == nil || got.GetSession() != "sess-1" {
		t.Fatalf("Discard request = %v, want session sess-1", got)
	}
}

var _ element.Node
