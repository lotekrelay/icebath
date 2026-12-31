package web

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

// The transcript of the active conversation, and its last turn.
const (
	logTalk  = `document.querySelector('.page:not([hidden]) .pane.active .talk')`
	logFirst = `document.querySelector('.page:not([hidden]) .pane.active .tn')`
	logLast  = `[...document.querySelectorAll('.page:not([hidden]) .pane.active .tn')].at(-1)`
)

// logFolder is the folder the agent works in.
func logFolder(r *rig) string { return filepath.Join(filepath.Dir(r.Dir), "work") }

// logFile writes a file for the agent to work on.
func logFile(r *rig, name, text string) string {
	r.t.Helper()
	path := filepath.Join(logFolder(r), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
	return path
}

// logSend gives the page events of the server, as its stream does. After window.hold is set it only gets them ready, and window.release gives them.
func logSend(r *rig, session string, events ...*agentv1.WatchResponse) {
	r.t.Helper()
	all := make([]string, len(events))
	for i, e := range events {
		data, err := protojson.Marshal(e)
		if err != nil {
			r.t.Fatal(err)
		}
		all[i] = string(data)
	}
	r.Eval(`Promise.all([import('/webapp/js/link/sessions.js'), import('/webapp/js/gen/plugins_agent.js'), import('/webapp/js/core/signal.js')]).then(([s, g, c]) => {
		c.root((end) => { const on = s.follow('', `+quoted(session)+`); const all = [`+strings.Join(all, ",")+`].map(e => g.WatchResponse.decode(e)), give = () => { for (const e of all) for (const l of [...on.listeners]) l.event(e); setTimeout(end, 0) }
			if (window.hold) { window.hold = false; window.release = give } else give() })
	})`, nil)
}

func logMessage(m *sessionsv1.Message) *agentv1.WatchResponse {
	return &agentv1.WatchResponse{Event: &agentv1.WatchResponse_Message{Message: m}}
}

const logClient = `package relay

import "context"

// reconnect takes the place of a connection that broke.
func (c *Client) reconnect(ctx context.Context) error {
	next, err := c.dial(ctx)
	if err != nil {
		return err
	}
	c.conn = next
	go c.read(next)
	return nil
}
`

// TestChatLogTurn runs a whole turn: reads, a failed read, a command with colors, a difference and a subagent, all from the server's own events.
func TestChatLogTurn(t *testing.T) {
	m := newModel(t)
	r := talk(t, m, options{Prepare: func(r *rig) {
		logFree(r)
		file := logFile(r, "client.go", logClient)
		m.On("Fix the leak", say{Think: "The old reader outlives its connection. I should look at the file first.", Text: "The reader outlives its connection, so I will make the old one finish first.", Tool: "read_file", Args: map[string]any{"path": file}},
			say{Tool: "search_files", Args: map[string]any{"pattern": "read", "path": filepath.Dir(file)}},
			say{Tool: "read_file", Args: map[string]any{"path": filepath.Join(filepath.Dir(file), "missing.go")}},
			say{Tool: "patch", Args: map[string]any{"mode": "replace", "path": file, "old_string": "\tc.conn = next\n\tgo c.read(next)", "new_string": "\tc.conn.CloseNow()\n\t<-c.readDone // the old reader has returned\n\tc.conn, c.readDone = next, make(chan struct{})\n\tgo c.read(next, c.readDone)"}},
			say{Tool: "terminal", Args: map[string]any{"command": "printf 'ok   relay\\n\\033[31mFAIL\\033[0m gateway\\n'; exit 3"}},
			say{Tool: "delegate_task", Args: map[string]any{"tasks": []any{map[string]any{"goal": "Audit the gateway", "context": "The repository"}}}},
			say{Text: "`gateway/ws` has the **same bug** at [dial.go](https://example.com/dial.go), with one difference:\n\n1. its reader owns the ping timer\n2. it never joins\n\n```go\nfunc (c *Client) close() { <-c.readDone } // joined\n```\n\n| Place | Leaks |\n| --- | ---: |\n| relay | 0 |\n| gateway | 14 |"})
		m.On("Audit the gateway", say{Text: "One reader for the whole gateway."})
	}})
	r.Say("Fix the leak")
	session := r.Session()
	// The server checks the changed file with the tools of its language, which takes a while on a busy computer.
	r.Within(2*time.Minute, "the answer", `document.body.innerText.includes('same bug')`)
	r.Idle(session)
	r.Until("the turn to fold", logFirst+`.querySelector('.l-fold')?.getAttribute('aria-expanded') === 'false'`)
	// What failed stays open under the folded work, in the server's words and not as JSON.
	r.Until("the failures", logFirst+`.querySelectorAll('.tool').length >= 2 && `+logFirst+`.innerText.includes('missing.go') && !`+logFirst+`.innerText.includes('{"')`)
	r.Shot("turn-folded")
	r.Press("Alt+J")
	r.Until("the focus on the turn", `document.activeElement === `+logFirst)
	r.Press("Enter")
	r.Until("the work", logFirst+`.querySelector('.diff .a em') && `+logFirst+`.querySelector('.term')?.innerText.includes('FAIL gateway') && `+logFirst+`.querySelector('.tool .end .up')`)
	r.See("exit 3")
	r.See("Audit the gateway")
	r.Shot("turn-open")
	r.Eval(logTalk+`.scrollTop = 0`, nil)
	r.Shot("turn-open-top")
	var text string
	r.Eval(logTalk+`.innerText`, &text)
	if strings.Contains(text, `{"`) || strings.Contains(text, `":`) {
		t.Errorf("The transcript shows JSON:\n%s", text)
	}
	// The summary is the server's.
	r.Until("the server's summary", logFirst+`.querySelector('.l-fold').innerText.includes('edited 1 file +4 -2')`)
	// The run of quiet reads opens and closes again.
	r.Until("the run of reads", logFirst+`.querySelector('.run-of .opens')`)
	r.Eval(logFirst+`.querySelector('.run-of .opens').focus()`, nil)
	r.Press("Enter")
	r.Until("the reads", logFirst+`.querySelectorAll('.run-of .inside .tool').length === 2`)
	r.Press("Enter")
	r.Until("the run to close", `!`+logFirst+`.querySelector('.run-of .inside')`)
	r.Eval(logFirst+`.focus()`, nil)
	r.Press("Enter")
	r.Until("the work to fold again", logFirst+`.querySelector('.l-fold').getAttribute('aria-expanded') === 'false' && !`+logFirst+`.querySelector('.diff')`)
}

// TestChatLogStaysPut streams a reply. It is followed at the end, and a person who scrolled up stays where they are.
func TestChatLogStaysPut(t *testing.T) {
	m := newModel(t)
	var long strings.Builder
	for i := range 90 {
		fmt.Fprintf(&long, "Paragraph %d has some words of its own.\n\n", i)
	}
	first := make(chan struct{})
	m.On("Go on", say{Text: long.String() + "The very end.", Pause: 3 * time.Millisecond, Until: first})
	r := talk(t, m, options{})
	r.Say("Go on")
	session := r.Session()
	close(first)
	r.See("Paragraph 20 has")
	r.Until("the end to be followed", `(() => { const t = `+logTalk+`; return t.scrollTop > 100 && t.scrollHeight - t.clientHeight - t.scrollTop < 40 })()`)
	// A selection in what is written stays.
	r.Eval(`(() => { const p = [...`+logLast+`.querySelectorAll('.md p')].find(p => p.innerText.startsWith('Paragraph 18 ')); getSelection().selectAllChildren(p) })()`, nil)
	r.Press("PageUp")
	r.Eval(logTalk+`.scrollBy(0, -200)`, nil)
	r.Until("the way back", `document.querySelector('.back-down')`)
	var top, later float64
	at := `(() => { const b = ` + logTalk + `.getBoundingClientRect(); return document.elementFromPoint(b.left + 200, b.top + 200).closest('p,section').getBoundingClientRect().top })()`
	mark := `(() => { const b = ` + logTalk + `.getBoundingClientRect(); window.held = document.elementFromPoint(b.left + 200, b.top + 200).closest('p,section'); return ` + at + ` })()`
	r.Eval(mark, &top)
	r.See("Paragraph 70 has")
	r.See("the reply goes on")
	r.Eval(`window.held.getBoundingClientRect().top`, &later)
	if later != top {
		t.Errorf("What the person reads moved from %v to %v while the reply was written.", top, later)
	}
	r.Shot("stays-put")
	r.Idle(session)
	r.Until("the reply to end", `!document.querySelector('.going-on')`)
	r.Eval(`window.held.isConnected ? window.held.getBoundingClientRect().top : -1`, &later)
	if later != top {
		t.Errorf("What the person reads moved from %v to %v when the reply ended.", top, later)
	}
	r.Until("the selection", `getSelection().toString().startsWith('Paragraph 18 has')`)
	r.Eval(`document.querySelector('.back-down').click()`, nil)
	r.Until("the end", `!document.querySelector('.back-down') && (() => { const t = `+logTalk+`; return t.scrollHeight - t.clientHeight - t.scrollTop < 2 })()`)
	r.See("The very end.")
	// Everything the model sent is there.
	r.Until("every paragraph", logLast+`.querySelectorAll('.md p').length === 91`)
}

// logFree lets the agent work without asking.
func logFree(r *rig) {
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "tools.edit_approval", Value: "off"})
	ask(r, approvalsv1connect.NewApprovalsServiceClient(r.Conn).Mode, &approvalsv1.ModeRequest{Mode: "off"})
}

func logRemove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// logAll is the text of every message the server has of a conversation.
func logAll(r *rig, session string) string {
	r.t.Helper()
	var b strings.Builder
	for _, stored := range r.Stored(session) {
		b.WriteString(stored.GetText() + "\n")
	}
	return b.String()
}

// logSet changes a setting.
func logSet(r *rig, key, value string) {
	r.t.Helper()
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: key, Value: value, Consented: true})
}
