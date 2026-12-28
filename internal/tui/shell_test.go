package tui

import (
	"context"
	icebath "github.com/lotekrelay/icebath-server/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
	"github.com/lotekrelay/icebath/v3/internal/tui/views"
)

// mounted returns the shell on its own private server, in a terminal with the given size.
func mounted(t *testing.T, size style.Size, reply func(kittest.Asked) kittest.Reply) (*utility.Harness, *kit.Env, *chat.Controller) {
	t.Helper()
	env := kittest.Start(t, views.All()...)
	kittest.Model(t, env, reply)
	asks := chat.NewAsks()
	ctrl := chat.NewController(env, asks, func() {})
	env.Bind(kit.Hooks{OpenSession: ctrl.Open, NewSession: ctrl.New, Send: ctrl.Submit, Draft: ctrl.Write})
	asks.Follow(env.Life(), env.Client)
	if err := ctrl.LoadCommands(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := kittest.Mount(t, env, shell(shellProps{env: env, ctrl: ctrl, asks: asks}), size)
	return h, env, ctrl
}

// bare returns the shell on its own private server, without a model to answer messages.
func bare(t *testing.T, size style.Size) (*utility.Harness, *kit.Env, *chat.Controller) {
	t.Helper()
	env := kittest.Start(t, views.All()...)
	asks := chat.NewAsks()
	ctrl := chat.NewController(env, asks, func() {})
	env.Bind(kit.Hooks{OpenSession: ctrl.Open, NewSession: ctrl.New, Send: ctrl.Submit, Draft: ctrl.Write})
	ctrl.Check(context.Background())
	h := kittest.Mount(t, env, shell(shellProps{env: env, ctrl: ctrl, asks: asks}), size)
	return h, env, ctrl
}

func TestNoModel(t *testing.T) {
	h, _, _ := bare(t, style.Size{W: 110, H: 32})
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "Providers") && kittest.Shows(h, "No model is ready") })
	t.Log("\n" + h.Screen().String())
}

func TestPastedPicture(t *testing.T) {
	h, _, ctrl := mounted(t, style.Size{W: 110, H: 32}, nil)
	// The smallest possible PNG, a single pixel.
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89" +
		"\x00\x00\x00\rIDATx\x9cc\xf8\xcf\xc0\xf0\x1f\x00\x05\x00\x01\xff\x89\x99=\x1d\x00\x00\x00\x00IEND\xaeB`\x82")
	path := filepath.Join(t.TempDir(), "my shot.png")
	if err := os.WriteFile(path, png, 0o600); err != nil {
		t.Fatal(err)
	}
	h.Paste("'" + path + "' what is on it?")
	kittest.Settle(t, h, func() bool { return len(ctrl.Transcript().Attached().GetStaged()) == 1 })
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "my shot.png") })
	t.Log("\n" + h.Screen().String())
}

func TestQuitAsks(t *testing.T) {
	quit := make(chan struct{}, 1)
	env := kittest.Start(t, views.All()...)
	kittest.Model(t, env, func(kittest.Asked) kittest.Reply { return kittest.Reply{Text: "Slowly.", Pause: 30 * time.Second} })
	asks := chat.NewAsks()
	ctrl := chat.NewController(env, asks, func() { quit <- struct{}{} })
	env.Bind(kit.Hooks{OpenSession: ctrl.Open, NewSession: ctrl.New, Send: ctrl.Submit, Draft: ctrl.Write})
	h := kittest.Mount(t, env, shell(shellProps{env: env, ctrl: ctrl, asks: asks}), style.Size{W: 110, H: 32})
	h.Type("Take your time.")
	h.Press("enter")
	kittest.Settle(t, h, func() bool { return ctrl.Transcript().Busy() })
	h.Press("ctrl+q")
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "Quit icebath?") })
	t.Log("\n" + h.Screen().String())
	select {
	case <-quit:
		t.Fatal("the program quit without asking while a reply was running")
	default:
	}
	// The dialog's button is the last button with this label.
	quits := h.Find(utility.Query{Role: "button", Label: "Quit"})
	h.Click(quits[len(quits)-1])
	select {
	case <-quit:
	case <-time.After(10 * time.Second):
		t.Fatal("the program did not quit after the user confirmed")
	}
	for _, line := range ctrl.Depart(context.Background()) {
		t.Log(line)
	}
}

func TestChat(t *testing.T) {
	h, _, _ := mounted(t, style.Size{W: 110, H: 32}, func(a kittest.Asked) kittest.Reply {
		return kittest.Reply{Text: "Hello. This is **the model** speaking.\n\n- one\n- two\n"}
	})
	h.ExpectText("Type a message to start a session")
	t.Log("\n" + h.Screen().String())
	h.Type("Say hello.")
	h.Press("enter")
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "the model speaking") && kittest.Shows(h, "• two") })
	t.Log("\n" + h.Screen().String())
}

func TestSlashCompletion(t *testing.T) {
	h, _, _ := mounted(t, style.Size{W: 110, H: 32}, nil)
	h.Type("/mod")
	h.Advance(200 * time.Millisecond)
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "/model") })
	t.Log("\n" + h.Screen().String())
	h.Press("tab")
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "/model ") })
	h.Press("ctrl+u")
	h.Type("/pause")
	h.Press("escape")
	h.Press("enter")
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "paused") || kittest.Shows(h, "Paused") })
	t.Log("\n" + h.Screen().String())
}

func TestPaletteOpensView(t *testing.T) {
	h, _, _ := mounted(t, style.Size{W: 110, H: 32}, nil)
	h.Press("ctrl+k")
	h.ExpectText("Go to a view or run a command")
	h.Type("emergency")
	t.Log("\n" + h.Screen().String())
	h.Press("enter")
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "Held work") })
	t.Log("\n" + h.Screen().String())
	h.Press("escape")
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "Type a message to start a session") })
}

func TestApproval(t *testing.T) {
	var shell string
	h, env, _ := mounted(t, style.Size{W: 110, H: 36}, func(a kittest.Asked) kittest.Reply {
		if role, _ := a.Last(); role == "tool" {
			return kittest.Reply{Text: "The command ran."}
		}
		return kittest.Reply{Tool: shell, Args: `{"command":"rm -rf ./build && echo cleaned"}`}
	})
	listed, err := toolsv1connect.NewToolServiceClient(env.Conn()).List(context.Background(), &toolsv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var shells []string
	for _, tool := range listed.GetTools() {
		if tool.GetDisplay().GetIcon() == toolsv1.ToolIcon_TOOL_ICON_SHELL {
			shells = append(shells, tool.GetName())
		}
	}
	t.Log("shell tools:", shells)
	shell = "terminal"
	t.Log("shell tool:", shell)
	h.Type("Clean the build folder.")
	h.Press("enter")
	kittest.Settle(t, h, func() bool {
		return kittest.Shows(h, "asks for approval") || kittest.Shows(h, "The command ran") || kittest.Shows(h, "did not finish")
	})
	t.Log("\n" + h.Screen().String())
	if kittest.Shows(h, "asks for approval") {
		h.Press("y")
		kittest.Settle(t, h, func() bool { return kittest.Shows(h, "The command ran") })
		t.Log("\n" + h.Screen().String())
	}
	if !strings.Contains(h.Screen().String(), "The command ran") {
		t.Fatal("the reply after the tool call did not appear")
	}
}

// TestJoined sends the program the events of joining a server, with and without a session in the chat.
func TestJoined(t *testing.T) {
	env := kittest.Start(t, views.All()...)
	kittest.Model(t, env, nil)
	asks := chat.NewAsks()
	ctrl := chat.NewController(env, asks, func() {})
	p := &program{ctx: env.Life(), asks: asks, stage: state.NewStore(stage{}), lang: state.NewStore("en"), env: env, ctrl: ctrl}
	h := kittest.Mount(t, env, shell(shellProps{env: env, ctrl: ctrl, asks: asks}), style.Size{W: 110, H: 32})
	joined := icebath.Event{Kind: icebath.EventJoined, Reach: env.Client.Reach()}
	p.heard(joined)
	h.Type("Say hello.")
	h.Press("enter")
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "Hello from the model.") })
	p.heard(joined)
	p.heard(icebath.Event{Kind: icebath.EventFell, Text: "The saved server does not answer."})
	p.heard(icebath.Event{Kind: icebath.EventNotice, Text: "A notice from the server."})
	kittest.Settle(t, h, func() bool {
		return kittest.Shows(h, "Hello from the model.") && kittest.Shows(h, "A notice from the server.")
	})
	// A window that joins again says hello on another goroutine. Wait for that call before the test ends.
	time.Sleep(300 * time.Millisecond)
}
