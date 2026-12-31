package safety_test

import (
	"strings"
	"testing"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/safety"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// TestARequestOfAnotherProfileSaysWhoseItIs has a conversation of another profile wait, held by the window as the one on screen is. The list
// names its profile, and the answer reaches it.
func TestARequestOfAnotherProfileSaysWhoseItIs(t *testing.T) {
	model := riskyModel(t)
	session := ""
	holds := component.New(func(c *state.Ctx, id string) element.Node {
		link.Session(c, "work", id)
		return component.Text("A conversation of another profile")
	})
	watch := func(string) {}
	aside := component.View(func(c *state.Ctx) element.Node {
		id, set := state.UseState(c, "")
		watch = set
		return holds(id)
	})
	// The conversation stays on screen beside the page, as a pane of it would.
	place := safety.Place()
	page := place.Pages[0].View
	place.Pages[0].View = func(v shell.Visit) element.Node {
		return component.Col(component.Props{FlexGrow: 1, MinHeight: 0}, page(v), aside())
	}
	r := harness.Start(t, harness.Options{Places: []shell.Place{place}, Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		if _, err := profilev1connect.NewProfileServiceClient(conn).Create(background(t), &profilev1.CreateRequest{Name: "work", From: "default", Clone: true}); err != nil {
			t.Fatal(err)
		}
	}})
	own := r.Link.Client().Conn()
	made, err := sessionsv1connect.NewSessionServiceClient(own).Create(background(t), &sessionsv1.CreateRequest{Title: "Work chat", Directory: t.TempDir(), Profile: "work"})
	if err != nil {
		t.Fatal(err)
	}
	session = made.GetSession().GetId()
	r.Act(func() { watch(session) })
	if _, err := agentv1connect.NewAgentServiceClient(own).Send(background(t), &agentv1.SendRequest{SessionId: session, Profile: "work", Text: "RISK", RequestId: "one"}); err != nil {
		t.Fatal(err)
	}
	r.See("1 waiting")
	r.See("In the profile work")
	r.See("Work chat")
	r.See("This window works in")
	r.Shot("waiting-other-profile")
	r.Keys("a")
	r.Until("the request", func() bool { return asking(r) })
	r.Keys("y")
	r.Until("the command to run", func() bool { return strings.Contains(strings.Join(model.Told(), " "), "approved by the user") })
	r.See("Nothing waits for you")
}
