package automations_test

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/automations"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func TestMain(m *testing.M) { harness.Main(m) }

// looks are the ways each page is driven and looked at.
var looks = map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}}

// start opens a window with the place and a stand-in for the conversation, which shows which session it was opened for.
func start(t *testing.T, o harness.Options) *harness.Rig {
	t.Helper()
	chat := shell.Place{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Conversation", Console: true, View: func(v shell.Visit) element.Node {
		return component.Text("The conversation " + v.Session)
	}}}}
	o.Places = []shell.Place{automations.Place(), chat}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// must returns what a call answered and ends the test when it failed.
func must[T any](t *testing.T, value T, err error) T {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func set(t *testing.T, conn link.Conn, key, value string) {
	t.Helper()
	saved, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: key, Value: value, Consented: true})
	must(t, saved, err)
}

func jobsOf(t *testing.T, conn link.Conn) []*cronv1.Job {
	t.Helper()
	all, err := cronv1connect.NewCronServiceClient(conn).List(background(t), &cronv1.ListRequest{})
	return must(t, all, err).GetJobs()
}

func runsOf(t *testing.T, conn link.Conn) *runnerv1.ListResponse {
	t.Helper()
	all, err := runnerv1connect.NewRunnerServiceClient(conn).List(background(t), &runnerv1.ListRequest{})
	return must(t, all, err)
}

// job makes a schedule without the window.
func job(t *testing.T, conn link.Conn, c *cronv1.Changes) *cronv1.Job {
	t.Helper()
	saved, err := cronv1connect.NewCronServiceClient(conn).Save(background(t), &cronv1.SaveRequest{Changes: c})
	return must(t, saved, err).GetJob()
}

// talk makes a conversation without the window and waits until the agent answered.
func talk(t *testing.T, conn link.Conn, text string) string {
	t.Helper()
	sent, err := agentv1connect.NewAgentServiceClient(conn).Send(background(t), &agentv1.SendRequest{Text: text, RequestId: text})
	id := must(t, sent, err).GetSessionId()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Get(background(t), &sessionsv1.GetRequest{Id: id})
		if err == nil && len(got.GetMessages()) > 1 {
			return id
		}
	}
	t.Fatal("The agent never answered ", text)
	return ""
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, listener, err)
	defer listener.Close()
	return listener.Addr().String()
}

// press goes to a button with Tab and presses it.
func press(r *harness.Rig, label string) {
	r.T.Helper()
	r.TabTo("button", label)
	r.Keys("enter")
}

// fill goes to a field with Tab and types into it.
func fill(r *harness.Rig, label, text string) {
	r.T.Helper()
	r.TabTo("textbox", label)
	r.Type(text)
}

// again goes to a field with Tab and types in place of what it holds.
func again(r *harness.Rig, label, text string) {
	r.T.Helper()
	r.TabTo("textbox", label)
	r.Keys("ctrl+e", "ctrl+u")
	r.Type(text)
}

// opened waits until an item that was just made has the keyboard: its row beside the detail, or its first button where the detail is a page.
func opened(r *harness.Rig, name, list, button string) {
	r.T.Helper()
	if name != "small" {
		on(r, list)
		return
	}
	r.Until("the button "+button+" to have the keyboard, not "+r.Focus(), func() bool { return r.Focus() == "button "+button })
}

// on waits until the list with a label has the keyboard.
func on(r *harness.Rig, label string) {
	r.T.Helper()
	defer func() {
		if r.T.Failed() {
			r.T.Logf("%s has the keyboard.", r.Focus())
		}
	}()
	r.Until("the list "+label+" to have the keyboard", func() bool { return r.Focus() == "listbox "+label })
}

// long is an answer longer than what the list of runs carries.
var long = "The report begins. " + strings.Repeat("One more line of the report. ", 60) + "The report ends here."
