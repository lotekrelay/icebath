package log_test

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// The stored conversations of these tests: one of 2,000 messages, and one that was summarized once and goes on in a second part.
const (
	longID   = "20260101_000001_aaaaaa"
	firstID  = "20260101_000002_bbbbbb"
	secondID = "20260101_000003_cccccc"
)

// turns returns stored turns of four messages each: a question, a command, its output and the answer.
func turns(from, to int, at time.Time) []*sessionsv1.Message {
	var all []*sessionsv1.Message
	for i := from; i < to; i++ {
		n, call := strconv.Itoa(i), "call-"+strconv.Itoa(i)
		for k, m := range []*sessionsv1.Message{
			{Role: sessionsv1.Role_ROLE_USER, Text: "Question " + n + " about the harbour."},
			{Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "", ToolCalls: []*sessionsv1.ToolCall{{Id: call, Name: "terminal", Arguments: `{"command":"measure ` + n + `"}`}}},
			{Role: sessionsv1.Role_ROLE_TOOL, ToolCallId: call, ToolName: "terminal", Text: `{"output":"depth ` + n + `\nwidth ` + n + `","exit_code":0,"error":null}`},
			{Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "Answer " + n + ".\n\nThe harbour is **" + n + "** feet deep, with `buoy-" + n + "` at its mouth.\n\n- It fills at noon.\n- It empties at six."},
		} {
			m.Time = timestamppb.New(at.Add(time.Duration(4*i+k) * time.Second))
			all = append(all, m)
		}
	}
	return all
}

// keep stores the conversations as an import does.
func keep(t *testing.T, conn link.Conn) {
	t.Helper()
	at := time.Now().Add(-48 * time.Hour)
	session := func(id, title string) *sessionsv1.Session {
		return &sessionsv1.Session{Id: id, Title: title, TitleSource: "user", Source: "tui", Created: timestamppb.New(at), Updated: timestamppb.New(at)}
	}
	first, second := session(firstID, "The harbour"), session(secondID, "The harbour")
	first.EndReason, first.Ended = "compression", timestamppb.New(at.Add(2*time.Hour))
	second.ParentId, second.Relation, second.Created = firstID, "continuation", timestamppb.New(at.Add(2*time.Hour))
	summary := &sessionsv1.Message{Role: sessionsv1.Role_ROLE_USER, Summary: true, Text: "The harbour was measured many times.", Time: timestamppb.New(at.Add(2 * time.Hour))}
	if _, err := sessionsv1connect.NewSessionServiceClient(conn).Import(background(t), &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{
		{Session: session(longID, "A long one"), Messages: turns(0, 500, at)},
		{Session: first, Messages: turns(0, 600, at)},
		{Session: second, Messages: append([]*sessionsv1.Message{summary}, turns(600, 620, at.Add(2*time.Hour))...)},
	}}); err != nil {
		t.Fatal(err)
	}
	// A conversation of more messages than this opens with its last part alone.
	if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "sessions.max_resume_messages", Value: "2200"}); err != nil {
		t.Fatal(err)
	}
}

// hit searches the stored conversations the way the search does and returns the message it finds in a session.
func (r *rig) hit(words, session string) int64 {
	r.T.Helper()
	found, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Search(background(r.T), &sessionsv1.SearchRequest{Query: words, Limit: 50})
	if err != nil {
		r.T.Fatal(err)
	}
	for _, h := range found.GetHits() {
		if h.GetSessionId() == session {
			return h.GetId()
		}
	}
	r.T.Fatalf("The search for %s finds %v.", words, found.GetHits())
	return 0
}

// TestLong opens conversations at what a search found, near and far, and streams a reply under 2,000 messages.
func TestLong(t *testing.T) {
	model := harness.NewModel(t)
	model.On("one more", harness.Say{Text: strings.Repeat("The tide comes in slowly. ", 160) + "High water.", Pause: 4 * time.Millisecond})
	r := start(t, model, harness.Options{Prepare: func(_ string, conn link.Conn) { keep(t, conn) }})

	r.chat.OpenAt("", longID, r.hit(`"buoy-37"`, longID))
	r.See("buoy-37 at its mouth")
	r.look("found")
	r.chat.OpenAt("", longID, r.hit(`"buoy-444"`, longID))
	r.See("buoy-444 at its mouth")
	r.Gone("buoy-37 at its mouth")

	// The found message is in the part that was summarized, which the live transcript no longer holds.
	r.chat.OpenAt("", secondID, r.hit(`"buoy-450"`, firstID))
	r.See("buoy-450 at its mouth")
	r.See("An earlier part of the conversation")
	r.look("found-earlier")
	r.Keys("alt+j", "home")
	r.See("Earlier messages (1,763)")
	r.Keys("enter")
	r.Gone("Earlier messages (1,763)")
	r.Keys("home")
	r.See("Earlier messages (1,643)")
	r.look("found-start")
	r.Keys("ctrl+end")
	r.See("buoy-619 at its mouth")
	r.Gone("An earlier part of the conversation")
	r.Keys("home")
	r.See("enter reads what came before")
	r.See("summarized for the agent")
	r.look("found-summary")
	r.Keys("enter")
	r.See("buoy-599 at its mouth")
	r.Keys("ctrl+end")
	r.See("buoy-619 at its mouth")
	if r.Shows("Tell the server") {
		t.Fatalf("Reading a stored conversation told of a failure.\n%s", r.Text())
	}

	r.chat.Open("", longID)
	r.See("buoy-499 at its mouth")
	r.Until("all of the conversation", func() bool { now, has := r.chat.Now(); return has && len(now.Entries()) == 2000 })
	r.Keys("escape")
	r.ask("one more")
	r.See("The tide comes in slowly.")
	var frames []time.Duration
	length := 0
	for r.chat.Busy() {
		began := time.Now()
		r.Advance(time.Second / 60)
		took := time.Since(began)
		now, _ := r.chat.Now()
		if draft, _ := now.Draft(); len(draft) != length { // Only frames that drew new words count.
			length = len(draft)
			frames = append(frames, took)
		}
	}
	slices.Sort(frames)
	if len(frames) < 20 {
		t.Fatalf("Only %d frames drew new words.", len(frames))
	}
	middle, slow := frames[len(frames)/2], frames[len(frames)*95/100]
	fmt.Printf("A frame under 2,000 messages takes %v in the middle of %d, and %v at the 95th percentile.\n", middle, len(frames), slow)
	if middle > 100*time.Millisecond {
		t.Errorf("The reply stutters: a frame takes %v.", middle)
	}
}
