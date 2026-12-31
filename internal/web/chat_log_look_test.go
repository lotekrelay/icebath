package web

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
)

// TestChatLogLook draws the states of the transcript and the reader in the light and on a phone, and looks for what is wrong with each. Those in
// the dark come from the other tests.
func TestChatLogLook(t *testing.T) {
	for _, as := range []struct {
		name string
		options
	}{{"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(as.name, func(t *testing.T) {
			m := newModel(t)
			think, plan := make(chan struct{}), make(chan struct{})
			var hit int64
			as.Prepare = func(r *rig) {
				logFree(r)
				logKeep(r)
				hit = logHit(r, `"buoy-150"`, logFirstID)
				logSet(r, "sessions.max_resume_messages", "100")
				file := logFile(r, "client.txt", logClient)
				m.On("Fix the leak", say{Think: "The old reader outlives its connection.", Text: "I will make the old reader finish first.", Tool: "read_file", Args: map[string]any{"path": file}},
					say{Tool: "search_files", Args: map[string]any{"pattern": "read", "path": filepath.Dir(file)}},
					say{Tool: "read_file", Args: map[string]any{"path": filepath.Join(filepath.Dir(file), "missing.go")}},
					say{Tool: "patch", Args: map[string]any{"mode": "replace", "path": file, "old_string": "\tc.conn = next", "new_string": "\tc.conn.CloseNow()\n\tc.conn = next"}},
					say{Tool: "terminal", Args: map[string]any{"command": "seq 1 20000"}},
					say{Text: "`gateway/ws` has the **same bug**, with one difference:\n\n1. its reader owns the ping timer\n2. it never joins\n\n```go\nfunc (c *Client) close() { <-c.readDone }\n```\n\n| Place | Leaks |\n| --- | ---: |\n| relay | 0 |\n| gateway | 14 |"})
			}
			m.On("Plan it", say{Think: strings.Repeat("The steps have to be small, and each has to prove itself. ", 12), Until: think, Tool: "todo", Args: map[string]any{"todos": []any{map[string]any{"id": "1", "content": "Find the leak", "status": "completed"}, map[string]any{"id": "2", "content": "Fix the reader", "status": "in_progress"}}}},
				say{Until: plan, Text: "Planned."})
			m.On("Remove it", say{Tool: "terminal", Args: map[string]any{"command": "rm -rf /var/tmp/nothing-of-anyone"}}, say{Text: "It stays."})
			m.On("Fail now", say{Fail: 400})
			r := talk(t, m, as.options)
			shot := func(name string) {
				t.Helper()
				r.Shot("look-" + as.name + "-" + name)
				// The browser leaves out the text of what it does not draw, and with it the names of the buttons there.
				r.Eval(`document.querySelector('.talk-in').classList.remove('many')`, nil)
				var wrong []string
				r.Eval(faults, &wrong)
				if len(wrong) > 0 {
					t.Errorf("%s:\n  %s", name, strings.Join(wrong, "\n  "))
				}
			}
			r.Say("Fix the leak")
			session := r.Session()
			r.Within(2*time.Minute, "the answer", `document.body.innerText.includes('same bug')`)
			r.Idle(session)
			r.Until("the turn to fold", logLast+`.querySelector('.l-fold')?.getAttribute('aria-expanded') === 'false'`)
			shot("folded")
			r.Press("Alt+J", "Enter")
			r.Until("the work", logLast+`.querySelector('.diff .a')`)
			r.Eval(logTalk+`.scrollTop = 0`, nil)
			shot("open")
			r.Eval(`[...document.querySelectorAll('.after-out button')].find(b => b.innerText.startsWith('Read all')).focus()`, nil)
			r.Press("Enter")
			r.Within(time.Minute, "every line", `document.querySelector('.reader-head')?.innerText.includes('20,000 lines')`)
			shot("reader")
			r.Press("/")
			r.Type("12345")
			r.Until("the line", `document.querySelector('.reader .l-ln.now mark')?.innerText === '12345'`)
			shot("reader-search")
			r.Press("Escape")
			r.Until("the reader to close", `!document.querySelector('.reader')`)
			r.Eval(message+`.focus()`, nil)

			r.Say("Plan it")
			r.Until("the reasoning", `document.querySelector('.ticker')`)
			shot("reasoning")
			close(think)
			r.Until("the to-do list", `document.querySelector('.l-doing')`)
			shot("todo")
			r.Press("Alt+J", "Home")
			r.See("The reply goes on")
			shot("way-back")
			close(plan)
			r.Idle(session)
			r.Press("End", "o")
			r.Until("the overview", `document.querySelectorAll('button.turn').length === 2`)
			shot("overview")
			r.Press("o")
			r.Until("the turns", `!document.querySelector('button.turn')`)
			r.Press("r")
			r.Until("the reactions", `document.activeElement.getAttribute('aria-label') === '👍'`)
			shot("react")
			r.Press("Escape")
			r.Eval(message+`.focus()`, nil)

			ask(r, approvalsv1connect.NewApprovalsServiceClient(r.Conn).Mode, &approvalsv1.ModeRequest{Mode: "manual"})
			r.Say("Remove it")
			r.Until("the request", `document.querySelector('.l-tail').innerText.includes('rm -rf')`)
			shot("request")
			r.Press("Alt+J", "Home")
			r.See("A request waits below")
			shot("request-below")
			r.Press("End")
			r.Eval(message+`.focus()`, nil)
			// A card takes no answer in the moment after it came.
			time.Sleep(700 * time.Millisecond)
			r.Press("Ctrl+Alt+0")
			r.See("It stays.")
			r.Idle(session)
			r.Say("Fail now")
			r.Within(time.Minute, "the failure", `document.querySelector('.l-tail').innerText.includes('refused the format')`)
			shot("failure")

			r.Visit("chat/" + logSecondID + "?message=" + strconv.FormatInt(hit, 10))
			r.Within(time.Minute, "the message that was found", `document.querySelector('.l-marked')?.innerText.includes('buoy-150')`)
			shot("found")
		})
	}
}
