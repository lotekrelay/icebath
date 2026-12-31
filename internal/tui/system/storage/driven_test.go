package storage

import (
	"bufio"
	"database/sql"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	diskcleanupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// change runs SQL on the store of a scratch server, for what no method of the server makes.
func change(t *testing.T, conn link.Conn, statement string, args ...any) {
	t.Helper()
	alter(t, where(t, conn), statement, args...)
}

// alter runs SQL on the database at path.
func alter(t *testing.T, path, statement string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(statement, args...); err != nil {
		t.Fatal(err)
	}
}

// indexed counts the messages in the search index, which search itself makes up for by reading the messages.
func indexed(t *testing.T, conn link.Conn) int {
	t.Helper()
	db, err := sql.Open("sqlite", where(t, conn))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n := 0
	if err := db.QueryRow(`SELECT COUNT(*) FROM messages_fts_docsize`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// begun is when the conversations of the tasks started: two days ago, and m minutes.
func begun(m int) *timestamppb.Timestamp { return ago(48*time.Hour - time.Duration(m)*time.Minute) }

func say(role sessionsv1.Role, text string, m int) *sessionsv1.Message {
	return &sessionsv1.Message{Role: role, Text: text, Time: begun(m)}
}

const user, model = sessionsv1.Role_ROLE_USER, sessionsv1.Role_ROLE_ASSISTANT

// parted stores a conversation of a chat app and, five minutes later, the one that went on with it and lost its chat.
func parted(t *testing.T, conn link.Conn, donor, orphan, key string) {
	t.Helper()
	put(t, conn, &sessionsv1.Transcript{Session: &sessionsv1.Session{Id: donor, Title: "First half", Source: "telegram", Created: begun(0), Updated: begun(5), Peer: &sessionsv1.Peer{UserId: "42"}},
		Messages: []*sessionsv1.Message{say(user, "Hello", 0), say(model, "Hello.", 5)}},
		&sessionsv1.Transcript{Session: &sessionsv1.Session{Id: orphan, Title: "Second half", Source: "telegram", Created: begun(10), Updated: begun(12), Peer: &sessionsv1.Peer{UserId: "42"}},
			Messages: []*sessionsv1.Message{say(user, "Go on", 11), say(model, "Going on.", 12)}})
	change(t, conn, `UPDATE sessions SET session_key = ?, chat_id = '42', chat_type = 'dm' WHERE id = ?`, key, donor)
}

// marker stores a conversation with a reply that is only the marker of a tool call, and bare reports whether it still is.
func marker(t *testing.T, conn link.Conn, id string) {
	t.Helper()
	call, result := say(model, "[terminal]", 1), say(sessionsv1.Role_ROLE_TOOL, "main.go", 2)
	call.ToolCalls, result.ToolCallId = []*sessionsv1.ToolCall{{Id: "call-1", Name: "terminal", Arguments: `{"command":"ls"}`}}, "call-1"
	put(t, conn, &sessionsv1.Transcript{Session: &sessionsv1.Session{Id: id, Title: "Marked", Source: "tui", Created: begun(0), Updated: begun(3)},
		Messages: []*sessionsv1.Message{say(user, "List the files", 0), call, result, say(model, "One file.", 3)}})
}

func bare(t *testing.T, conn link.Conn, id string) bool {
	t.Helper()
	return slices.ContainsFunc(get(t, conn, id).GetMessages(), func(m *sessionsv1.Message) bool { return m.GetText() == "[terminal]" })
}

// where returns the file of the store.
func where(t *testing.T, conn link.Conn) string {
	t.Helper()
	stats, err := store(conn).Stats(background(t), &sessionsv1.StatsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return stats.GetPath()
}

func put(t *testing.T, conn link.Conn, all ...*sessionsv1.Transcript) {
	t.Helper()
	if _, err := store(conn).Import(background(t), &sessionsv1.ImportRequest{Transcripts: all}); err != nil {
		t.Fatal(err)
	}
}

func ago(d time.Duration) *timestamppb.Timestamp { return timestamppb.New(time.Now().Add(-d)) }

func get(t *testing.T, conn link.Conn, id string) *sessionsv1.GetResponse {
	t.Helper()
	got, err := store(conn).Get(background(t), &sessionsv1.GetRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestPruneWaitsForAnotherWriter has another process write to the store. The server gives up after a while and says so, nothing is gone,
// and the same deletion works once that process is done.
func TestPruneWaitsForAnotherWriter(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Prepare = fill(t)
		r := start(t, o)
		r.See("5 conversations")
		r.Keys("2")
		r.See("3 conversations would go")
		other := harness.Program(t)
		other.Env = append(other.Env, writes+"="+where(t, r.Conn))
		other.Stderr = os.Stderr
		in, err := other.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := other.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := other.Start(); err != nil {
			t.Fatal(err)
		}
		done := false
		end := func() {
			if !done {
				done = true
				_ = in.Close()
				_ = other.Wait()
			}
		}
		t.Cleanup(end)
		if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "holding\n" {
			t.Fatalf("The other process said %q: %v", line, err)
		}
		r.TabTo("button", "Delete these 3")
		r.Keys("enter")
		r.See("Delete 3 conversations?")
		r.Keys("y")
		r.Gone("Delete 3 conversations?")
		for end := time.Now().Add(100 * time.Second); !r.Shows("✕") && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			r.Advance(50 * time.Millisecond) // The server itself waits for a minute first.
		}
		r.See("✕")
		r.See("3 conversations would go")
		r.Shot("prune-busy-" + name)
		same(t, "while the other process writes", held(t, r.Conn), ids(0, 1, 2, 3, 4))
		end()
		r.TabTo("button", "Delete these 3")
		r.Keys("enter")
		r.See("Delete 3 conversations?")
		r.Keys("y")
		r.See("Deleted 3 conversations.")
		same(t, "once it is done", held(t, r.Conn), ids(3, 4))
	})
}

// TestARunningSessionKeepsItsPrompt repairs prompts while a reply runs in the session with the broken one.
func TestARunningSessionKeepsItsPrompt(t *testing.T) {
	const busy, idle = "20250801_090000_aaaabb", "20250802_090000_bbbbcc"
	looks(t, func(t *testing.T, name string, o harness.Options) {
		model, open := harness.NewModel(t), make(chan struct{})
		defer close(open)
		model.On("HOLD", harness.Say{Text: "Done.", Until: open})
		o.Prepare = func(_ string, conn link.Conn) {
			model.Connect(t, conn)
			for _, id := range []string{busy, idle} {
				put(t, conn, &sessionsv1.Transcript{Session: &sessionsv1.Session{Id: id, Title: id, Source: "tui", Created: ago(time.Hour), Updated: ago(time.Hour)}, SystemPrompt: "You help.",
					Tools: []string{"memory", "skill_view", "session_search"}, Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "Hello", Time: ago(time.Hour)}}})
			}
		}
		r := start(t, o)
		if _, err := agentv1connect.NewAgentServiceClient(r.Conn).Send(background(t), &agentv1.SendRequest{SessionId: busy, Text: "HOLD", RequestId: "hold"}); err != nil {
			t.Fatal(err)
		}
		r.Until("the reply to run", func() bool { return len(model.Asked()) > 0 })
		found := func() []string {
			got, err := store(r.Conn).RepairPrompts(background(t), &sessionsv1.RepairPromptsRequest{})
			if err != nil {
				t.Fatal(err)
			}
			var all []string
			for _, f := range got.GetFindings() {
				all = append(all, f.GetId())
			}
			slices.Sort(all)
			return all
		}
		same(t, "broken before", found(), []string{busy, idle})
		r.Keys("6")
		r.See("Terminal clients")
		r.TabTo("button", "Check for broken ones")
		r.Keys("enter")
		r.See("2 stored prompts are broken.")
		r.TabTo("button", "Repair 2")
		r.Keys("enter")
		r.See("Repair 2 stored prompts?")
		r.Keys("y")
		r.See("One prompt was repaired.")
		r.See("One session is in use")
		r.TabTo("button", "Repair one")
		if !narrow(r) {
			r.See("Left alone")
			r.See(busy)
		}
		r.Shot("prompt-held-" + name)
		same(t, "broken after", found(), []string{busy})
	})
}

// TestTasksDoTheirWork runs each task that finds something to do to its last message, and reads the effect back.
func TestTasksDoTheirWork(t *testing.T) {
	const (
		donor, orphan = "20250901_090000_d00000", "20250901_091000_0f0000"
		key           = "agent:main:telegram:dm:42"
		skilled       = "20250902_090000_5c1000"
		empty         = "20250903_090000_e00000"
		marked        = "20250904_090000_3a0000"
	)
	for _, work := range []struct {
		shot, name, asks string // The question before it, empty for a task that asks nothing.
		prepare          func(t *testing.T, conn link.Conn)
		undone           func(t *testing.T, conn link.Conn) bool
	}{
		{"rebuild", "Rebuild the search index", "", func(t *testing.T, conn link.Conn) {
			change(t, conn, `INSERT INTO messages_fts(messages_fts) VALUES ('delete-all')`)
		},
			func(t *testing.T, conn link.Conn) bool { return indexed(t, conn) == 0 }},
		{"reconnect", "Reconnect lost chats", "Reconnect lost chats?", func(t *testing.T, conn link.Conn) {
			parted(t, conn, donor, orphan, key)
		}, func(t *testing.T, conn link.Conn) bool {
			return get(t, conn, orphan).GetSession().GetPeer().GetSessionKey() != key
		}},
		{"retitle", "Retitle conversations", "Retitle conversations?", func(t *testing.T, conn link.Conn) {
			put(t, conn, &sessionsv1.Transcript{Session: &sessionsv1.Session{Id: skilled, Title: "/review", TitleSource: "derived", Source: "tui", Created: begun(0), Updated: begun(1)},
				Messages: []*sessionsv1.Message{say(user, `[IMPORTANT: The user has invoked the "review" skill. The full skill content is loaded below.]`+"\n\nRead the code.\n\nThe user has provided the following instruction alongside the skill invocation: Check the parser for leaks", 0), say(model, "Checked.", 1)}})
		}, func(t *testing.T, conn link.Conn) bool {
			return !strings.Contains(get(t, conn, skilled).GetSession().GetTitle(), "parser")
		}},
		{"sweep", "Sweep up abandoned ones", "Sweep up abandoned ones?", func(t *testing.T, conn link.Conn) {
			put(t, conn, &sessionsv1.Transcript{Session: &sessionsv1.Session{Id: empty, Source: "tui", Created: begun(0), Updated: begun(0), Ended: begun(1), EndReason: "new_session"}})
		}, func(t *testing.T, conn link.Conn) bool { return slices.Contains(held(t, conn), empty) }},
		{"markers", "Clear bare tool markers", "Clear bare tool markers?", func(t *testing.T, conn link.Conn) {
			marker(t, conn, marked)
		}, func(t *testing.T, conn link.Conn) bool { return bare(t, conn, marked) }},
	} {
		t.Run(work.shot, func(t *testing.T) {
			looks(t, func(t *testing.T, name string, o harness.Options) {
				o.Prepare = func(dir string, conn link.Conn) { fill(t)(dir, conn); work.prepare(t, conn) }
				r := start(t, o)
				r.See("in profile default")
				if !work.undone(t, r.Conn) {
					t.Fatal("There is nothing for the task to do.")
				}
				pick(r, work.name)
				r.Keys("l")
				if narrow(r) {
					r.Until("the look to end", func() bool { return r.Shows("looked") })
				} else {
					r.See("looked")
				}
				r.Shot("task-" + work.shot + "-look-" + name)
				if !work.undone(t, r.Conn) {
					t.Fatal("Looking did it.")
				}
				r.Keys("u")
				if work.asks != "" {
					r.See(work.asks)
					r.Shot("task-" + work.shot + "-question-" + name)
					r.Keys("y")
				}
				r.Until("the task to end", func() bool { return r.Shows("✓ done") || r.Shows("! done") || r.Shows("✕ failed") })
				r.Shot("task-" + work.shot + "-" + name)
				if r.Shows("failed") || work.undone(t, r.Conn) {
					t.Fatalf("The task did not do its work:\n%s", r.Text())
				}
			})
		})
	}
}

// TestRailCountsWhatWaits puts a file that needs the person's word on the page's row of the rail.
func TestRailCountsWhatWaits(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		var path string
		o.Prepare = func(dir string, conn link.Conn) {
			path = filepath.Join(dir, "scratch", "large.bin")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, make([]byte, 40000), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "disk_cleanup.large_size", Value: "1000", Consented: true}); err != nil {
				t.Fatal(err)
			}
		}
		r := start(t, o)
		// row returns the page's row of the rail: the first cells of a window with room, and what lies over a small one up to its edge.
		row := func() string {
			for _, line := range strings.Split(r.Text(), "\n") {
				rail, _, over := strings.Cut(line, "▕")
				if !narrow(r) {
					rail = string([]rune(line)[:min(len([]rune(line)), 28)])
				} else if !over {
					continue
				}
				if rail = strings.TrimSpace(rail); strings.HasPrefix(rail, "Storage") {
					return rail
				}
			}
			return ""
		}
		counts := func() bool { return strings.HasSuffix(row(), "1") }
		if narrow(r) {
			r.Keys("ctrl+o")
		}
		r.Until("the page on the rail", func() bool { return row() != "" })
		if counts() {
			t.Fatalf("The rail counts something before anything waits: %q", row())
		}
		if _, err := files(r.Conn).Track(background(t), &diskcleanupv1.TrackRequest{Path: path, Category: "download"}); err != nil {
			t.Fatal(err)
		}
		r.Until("the number on the rail", counts)
		r.Shot("rail-" + name)
		if narrow(r) {
			r.Keys("esc")
			r.Gone("▕")
		}
		r.Keys("5")
		r.See("One waits for your word")
		r.Shot("files-waiting-" + name)
		pick(r, "large.bin")
		r.Keys("d")
		r.See("Delete large.bin?")
		r.Keys("y")
		r.Until("the file to go", func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
		back(r)
		if narrow(r) {
			r.Keys("ctrl+o")
		}
		r.Until("the number to go", func() bool { return row() != "" && !counts() })
	})
}

// TestAnotherServer works on a server that is not this window's own: what it reads and writes is on that server's computer, and it says so.
func TestAnotherServer(t *testing.T) {
	looks(t, func(t *testing.T, name string, o harness.Options) {
		o.Joins = true
		r := start(t, o)
		r.Move(harness.Other(t))
		folder := foreigners(t, r.Conn)["claude"]
		if strings.HasPrefix(folder, filepath.Dir(r.Dir)) {
			t.Fatalf("The window still asks its own server, which reads %s.", folder)
		}
		foreignFile(t, folder, "55555555-5555-4555-8555-555555555555", "Port the scheduler", 4)
		fill(t)("", r.Conn)
		r.See("5 conversations")

		r.Keys("4")
		r.See("where the server runs")
		if !r.Shows("Claude Code") {
			// The page read which programs keep conversations before this one had any.
			r.TabTo("combobox", "From")
			r.Keys("enter")
			r.See("Claude Code")
			r.Keys("down", "enter")
		}
		r.See("Port the scheduler")
		r.See("where the server runs")
		r.Shot("remote-import-" + name)
		pick(r, "Port the scheduler")
		r.Keys("u")
		r.See("is in profile default")
		if got := held(t, r.Conn); len(got) != len(chats)+1 {
			t.Fatalf("The other server holds %v.", got)
		}
		back(r)

		// An export stays on the server's computer, and comes back from there.
		stats, err := store(r.Conn).Stats(background(t), &sessionsv1.StatsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		r.Keys("3")
		r.TabTo("checkbox", "Keep the file on the server's computer")
		r.Keys("space")
		r.TabTo("button", "Save on the server's computer")
		r.Keys("enter")
		saved := filepath.Join(stats.GetExports(), "icebath_sessions.jsonl")
		r.Until("the export", func() bool { _, err := os.Stat(saved); return err == nil })
		r.Until("its end", func() bool { return r.Shows("✓") })
		r.Shot("remote-save-" + name)
		if _, err := store(r.Conn).Delete(background(t), &sessionsv1.DeleteRequest{Id: chats[0].id}); err != nil {
			t.Fatal(err)
		}
		r.TabTo("textbox", "File on this computer")
		r.TabTo("checkbox", "The file is on the server's computer")
		r.Keys("space")
		r.Keys("shift+tab")
		r.Type("/etc/hostname")
		r.TabTo("button", "Restore")
		r.Keys("enter")
		r.See("exports folder. Upload")
		r.Shot("remote-restore-refused-" + name)
		r.TabTo("textbox", "File on the server's computer")
		wipe(r)
		r.Type(saved)
		r.TabTo("button", "Restore")
		r.Keys("enter")
		r.Until("the conversation to be back", func() bool { return slices.Contains(held(t, r.Conn), chats[0].id) })
		r.Shot("remote-restore-" + name)

		// Only a window on the server's computer names files for a task.
		r.Keys("1")
		pick(r, "Rescue a damaged database")
		r.Keys("o")
		r.See("The files are on the server's computer")
		r.Shot("remote-rescue-form-" + name)
		r.TabTo("button", "Check what is readable")
		r.Keys("enter")
		r.See("Only a client on the server's")
		r.Shot("remote-rescue-refused-" + name)
	})
}

// shears is a proxy in front of a server that cuts the answer of one method short.
type shears struct {
	proxy *httputil.ReverseProxy
	clean bool // It ends the answer as if it were complete, instead of breaking the connection.
	armed atomic.Bool
	did   atomic.Bool
}

func (s *shears) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.armed.Load() && strings.HasSuffix(r.URL.Path, "SessionService/Maintain") {
		s.did.Store(true)
		w = &short{ResponseWriter: w, clean: s.clean}
	}
	s.proxy.ServeHTTP(w, r)
}

// short lets the first message of an answer through. Then it breaks the connection, or leaves out every other message and passes on how
// the answer ends, as when the server stops between two messages.
type short struct {
	http.ResponseWriter
	clean bool
	held  []byte // What came of a message that is not whole.
	first bool   // The first message is through.
}

func (w *short) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *short) Write(p []byte) (int, error) {
	const prefix, last = 5, 2 // A message starts with a flag and its length, and the flag marks the one that ends the answer.
	w.held = append(w.held, p...)
	for len(w.held) >= prefix {
		size := prefix + int(binary.BigEndian.Uint32(w.held[1:]))
		if len(w.held) < size {
			break
		}
		if w.first && !w.clean {
			panic(http.ErrAbortHandler)
		}
		if !w.first || w.held[0]&last != 0 {
			if _, err := w.ResponseWriter.Write(w.held[:size]); err != nil {
				return 0, err
			}
		}
		w.first, w.held = true, w.held[size:]
	}
	return len(p), nil
}

// TestATaskCutShortFails ends the answer of a task before the message that ends the task, which must never pass for done.
func TestATaskCutShortFails(t *testing.T) {
	for kind, clean := range map[string]bool{"broken": false, "early": true} {
		t.Run(kind, func(t *testing.T) {
			looks(t, func(t *testing.T, name string, o harness.Options) {
				o.Joins = true
				r := start(t, o)
				address, err := url.Parse(harness.Other(t))
				if err != nil {
					t.Fatal(err)
				}
				credentials := address.User
				address.User = nil
				s := &shears{proxy: httputil.NewSingleHostReverseProxy(address), clean: clean}
				s.proxy.FlushInterval = -1
				both, second := new(http.Protocols), new(http.Protocols) // The window and the server speak HTTP/2 without TLS.
				both.SetHTTP1(true)
				both.SetUnencryptedHTTP2(true)
				second.SetUnencryptedHTTP2(true)
				s.proxy.Transport = &http.Transport{Protocols: second}
				front := httptest.NewUnstartedServer(s)
				front.Config.Protocols = both
				front.Start()
				t.Cleanup(func() { // The window still follows streams through the proxy, and Close waits for each of them.
					_ = front.Config.Close()
					front.CloseClientConnections()
					front.Close()
				})
				through, _ := url.Parse(front.URL)
				through.User = credentials
				r.Move(through.String())
				r.See("in profile default")
				pick(r, "Compact the database")
				s.armed.Store(true)
				r.Keys("u")
				r.Until("the task to end", func() bool { return r.Shows("✕ failed") || r.Shows("✓ done") })
				if !s.did.Load() || r.Shows("✓ done") {
					t.Fatalf("A task whose answer was cut short passes for done:\n%s", r.Text())
				}
				if clean {
					r.See("stopped before it")
				} else {
					r.See("The connection to the server")
				}
				r.Shot("task-cut-" + kind + "-" + name)
				s.armed.Store(false)
				r.Keys("u")
				r.See("Database size changed")
			})
		})
	}
}
