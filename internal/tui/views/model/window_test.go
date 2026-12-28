package model

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// shell shows the page on top, like the program around the views.
var shell = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("The chat.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client under test, with its screen and the last message the views sent to the chat.
type window struct {
	*testing.T
	env  *kit.Env
	h    *utility.Harness
	sent atomic.Pointer[string]
}

// start returns a window on a new server. When model is set, the server has a provider with two models.
func start(t *testing.T, model bool, size style.Size) *window {
	t.Helper()
	w := &window{T: t, env: kittest.Start(t, Views()...)}
	w.env.Bind(kit.Hooks{Send: func(text string) { w.sent.Store(&text) }})
	if model {
		kittest.Model(t, w.env, nil)
	}
	w.h = kittest.Mount(t, w.env, shell(), size)
	return w
}

// session creates a session and shows it in the chat.
func (w *window) session() string {
	w.Helper()
	made, err := sessionsv1connect.NewSessionServiceClient(w.env.Conn()).Create(context.Background(),
		&sessionsv1.CreateRequest{Title: "Garden plans", Directory: w.TempDir()})
	if err != nil {
		w.Fatal(err)
	}
	id := made.GetSession().GetId()
	w.h.Act(func() {
		w.env.SetSession(kit.Session{ID: id, Title: "Garden plans", Folder: made.GetSession().GetDirectory()})
	})
	return id
}

// chat returns the server's answer about a session.
func (w *window) chat(id string) *agentv1.ChatResponse {
	w.Helper()
	r, err := agent(w.env).Chat(context.Background(), &agentv1.ChatRequest{SessionId: id})
	if err != nil {
		w.Fatal(err)
	}
	return r
}

// open opens a view.
func (w *window) open(target, arg string) {
	w.Helper()
	w.h.Act(func() { w.env.Open(target, arg) })
}

// see waits until a text shows. It also advances the clock, so that toasts disappear.
func (w *window) see(want string) {
	w.Helper()
	w.until("the text "+want, func() bool { return kittest.Shows(w.h, want) })
}

// gone waits until a text disappears.
func (w *window) gone(want string) {
	w.Helper()
	w.until("no text "+want, func() bool { return !kittest.Shows(w.h, want) })
}

// until waits until ok returns true.
func (w *window) until(what string, ok func() bool) {
	w.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); {
		if time.Now().After(end) {
			w.Fatalf("Waited for %s. The screen is\n%s", what, w.h.Screen().String())
		}
		time.Sleep(10 * time.Millisecond)
		w.h.Advance(100 * time.Millisecond)
	}
}

// show writes the screen to the log.
func (w *window) show(what string) {
	w.Helper()
	w.Log(what + "\n" + w.h.Screen().String())
}

// button clicks the last button with a label. If a dialog is open, that is the dialog's button.
func (w *window) button(label string) {
	w.Helper()
	w.h.Advance(20 * time.Second)
	all := w.h.Find(utility.Query{Role: "button", Label: label})
	if len(all) == 0 {
		w.Fatalf("There is no button %s. The screen is\n%s", label, w.h.Screen().String())
	}
	host := all[len(all)-1]
	w.h.Act(func() { host.ScrollIntoView(style.AlignAuto) })
	w.h.Click(host)
}

// pick chooses the first match in a filtered list.
func (w *window) pick() {
	w.Helper()
	w.h.Advance(time.Second)
	w.h.Press("enter")
}

// tab opens a tab.
func (w *window) tab(label string) {
	w.Helper()
	w.h.Advance(20 * time.Second)
	w.h.Click(w.h.Get(utility.Query{Role: "tab", Label: label}))
}

// write types text into the field with a label.
func (w *window) write(label, text string) {
	w.Helper()
	all := w.h.Find(utility.Query{Role: "textbox", Label: label})
	if len(all) == 0 {
		w.Fatalf("There is no field %s. The screen is\n%s", label, w.h.Screen().String())
	}
	host := all[len(all)-1]
	w.h.Act(func() { host.ScrollIntoView(style.AlignAuto) })
	w.h.Click(host)
	w.h.Type(text)
}

var (
	wide  = style.Size{W: 100, H: 30}
	small = style.Size{W: 80, H: 24}
)
