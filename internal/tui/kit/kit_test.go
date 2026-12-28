package kit_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1/pausev1connect"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/proto"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

var paused = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	got := kit.UseQuery(c, func(ctx context.Context) (*pausev1.GetResponse, error) {
		return pausev1connect.NewPauseServiceClient(env.Conn()).Get(ctx, &pausev1.GetRequest{})
	})
	return kit.Body(kit.BodyProps{About: "Emergency stop", Actions: []kit.Action{{Label: "Reload", Key: "r", Do: got.Reload}}},
		kit.Load(got, func(r *pausev1.GetResponse) element.Node {
			return kit.Detail(kit.DetailProps{Message: r, Empty: true})
		}))
})

func TestQueryAndDetail(t *testing.T) {
	env := kittest.Start(t)
	h := kittest.Mount(t, env, paused(), style.Size{})
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "Holds") })
	t.Log("\n" + h.Screen().String())
}

func TestForm(t *testing.T) {
	env := kittest.Start(t)
	var sent proto.Message
	h := kittest.Mount(t, env, component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		kit.Form(kit.FormProps{
			Message: &cronv1.SaveRequest{},
			OnSubmit: func(_ context.Context, m proto.Message) error {
				sent = m
				return nil
			},
		})), style.Size{W: 120, H: 60})
	t.Log("\n" + h.Screen().String())
	send := h.Get(utility.Query{Role: "button", Label: "Send"})
	h.Act(func() { send.ScrollIntoView(style.AlignAuto) })
	h.Click(send)
	kittest.Settle(t, h, func() bool { return sent != nil })
	t.Log(kit.JSON(sent))
}

func TestTableAndDialogs(t *testing.T) {
	env := kittest.Start(t)
	type row struct{ name, state string }
	rows := []row{{"alpha", "on"}, {"beta", "off"}}
	removed := ""
	table := kit.Table(kit.TableProps[row]{
		Label: "Things", Items: rows, Key: func(r row) string { return r.name },
		Columns: []kit.Column[row]{
			{Title: "Name", Text: func(r row) string { return r.name }},
			{Title: "State", Width: 8, Text: func(r row) string { return r.state }},
		},
		Actions: func(r row) []kit.Action {
			return []kit.Action{{
				Label: "Remove", Key: "d", Tone: style.Danger, Confirm: "Remove " + r.name + "?",
				Run: func(context.Context) error { removed = r.name; return nil },
			}}
		},
	})
	h := kittest.Mount(t, env, table, style.Size{W: 80, H: 24})
	h.ExpectText("alpha")
	h.Press("d")
	h.ExpectText("Remove alpha?")
	t.Log("\n" + h.Screen().String())
	h.Press("y")
	kittest.Settle(t, h, func() bool { return removed == "alpha" })

	env.Ask("Settings value", kit.FormProps{Message: &configv1.SetRequest{}})
	h.Act(func() {})
	h.ExpectText("Settings value")
	t.Log("\n" + h.Screen().String())
}

// TestNoRealBrowser checks that a test process cannot open a link in the user's real browser: every launcher the client library looks
// for resolves to one that does nothing.
func TestNoRealBrowser(t *testing.T) {
	if browser := os.Getenv("BROWSER"); browser != "" {
		t.Errorf("BROWSER is set to %q in a test process", browser)
	}
	for _, name := range []string{"xdg-open", "gio", "x-www-browser"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Errorf("%s is not on PATH: %v", name, err)
			continue
		}
		if !strings.HasPrefix(path, filepath.Join(os.TempDir(), "icebath-test-no-browser")) {
			t.Errorf("%s resolves to %s, which could open a real browser", name, path)
		}
		script, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(script), "exit 0") {
			t.Errorf("%s at %s is not the launcher that does nothing", name, path)
		}
	}
}
