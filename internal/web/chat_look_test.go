package web

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
)

// TestChatLook draws the conversation and each of its panels in the dark, in the light and on a phone, with a turn that has a command, a
// difference and a subagent, and looks for what is wrong with each.
func TestChatLook(t *testing.T) {
	for _, as := range []struct {
		name string
		options
	}{{"dark", options{}}, {"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(as.name, func(t *testing.T) {
			m := newModel(t)
			as.Prepare = func(r *rig) {
				ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "tools.edit_approval", Value: "off"})
				ask(r, approvalsv1connect.NewApprovalsServiceClient(r.Conn).Mode, &approvalsv1.ModeRequest{Mode: "off"})
				file := filepath.Join(filepath.Dir(r.Dir), "home", "client.go")
				if err := os.WriteFile(file, []byte("package relay\n\nfunc (c *Client) reconnect() {\n\tc.conn = next\n\tgo c.read(next)\n}\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				m.On("Fix the leak", say{Think: "The old reader outlives its connection.", Tool: "read_file", Args: map[string]any{"path": file}},
					say{Tool: "patch", Args: map[string]any{"mode": "replace", "path": file, "old_string": "\tc.conn = next\n", "new_string": "\tc.conn.CloseNow()\n\t<-c.done // the old reader has returned\n\tc.conn = next\n"}},
					say{Tool: "terminal", Args: map[string]any{"command": "for i in 1 2 3; do echo \"line $i\"; done; sleep 300", "background": true}},
					say{Tool: "delegate_task", Args: map[string]any{"tasks": []any{map[string]any{"goal": "Audit the gateway", "context": "The repository"}}}},
					say{Text: "The reader is joined now.\n\n- `client.go` waits for the old reader\n- the gateway owns one reader for good\n\n```go\n<-c.done\n```"})
				m.On("Audit the gateway", say{Text: "One reader for the whole gateway."})
			}
			r := talk(t, m, as.options)
			look := func(name string) {
				t.Helper()
				r.Until(name, `!document.querySelector('.page:not([hidden]) .skel') && !document.querySelector('.page:not([hidden]) .panel-in')?.innerText.includes('Reading')`)
				r.Shot("look-" + as.name + "-" + name)
				var wrong, far []string
				r.Eval(faults, &wrong)
				r.Eval(unreached, &far)
				// The menu of a row in the list of conversations opens with m on the row.
				far = slices.DeleteFunc(far, func(e string) bool { return strings.Contains(e, `"What can be done with `) })
				if len(wrong) > 0 {
					t.Errorf("%s:\n  %s", name, strings.Join(wrong, "\n  "))
				}
				if len(far) > 0 {
					t.Errorf("%s: the keyboard does not reach\n  %s", name, strings.Join(far, "\n  "))
				}
			}
			look("new")
			r.Say("Fix the leak")
			session := r.Session()
			r.See("The reader is joined now.")
			r.Idle(session)
			r.Say("/goal The upload test passes twenty times")
			r.Eventually("the goal", func() bool {
				return ask(r, r.agent().Controls, &agentv1.ControlsRequest{SessionId: session}).GetControl().GetGoal() != nil
			})
			r.Press("Escape")
			r.Say("/goal pause")
			r.Eventually("the pause", func() bool {
				return ask(r, r.agent().Controls, &agentv1.ControlsRequest{SessionId: session}).GetControl().GetGoal().GetStatus() == "paused"
			})
			r.Press("Escape")
			r.Idle(session)
			look("conversation")
			for _, panel := range []string{"chats", "recap", "queue", "agents", "goal", "context", "usage", "history", "processes", "folder", "settings", "voice"} {
				r.Visit("chat/" + session + "?panel=" + panel)
				r.Until(panel, `document.querySelector('.page:not([hidden]) section.panel .panel-in')?.innerText.trim().length > 10`)
				look(panel)
			}
			for _, about := range []string{"history&about=checkpoints", "history&about=storage", "context&about=prompt", "settings&about=shortcuts", "folder&about=client.go"} {
				r.Visit("chat/" + session + "?panel=" + about)
				r.Until(about, `document.querySelector('.page:not([hidden]) section.panel .panel-in')?.innerText.trim().length > 10`)
				look(strings.ReplaceAll(about, "&about=", "-"))
			}
		})
	}
}
