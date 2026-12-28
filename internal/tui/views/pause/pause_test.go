package pause

import (
	"testing"

	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

func TestPause(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := kittest.Mount(t, env, Views()[0].Render(""), style.Size{W: 120, H: 36})
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "This profile is not stopped") })
	t.Log("\n" + h.Screen().String())

	h.Press("p")
	h.ExpectText("Every profile")
	h.Click(h.Get(utility.Query{Role: "button", Label: "Stop"}))
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "Resume the agent") && !kittest.Shows(h, "Every profile") })
	kittest.Settle(t, h, func() bool { return !kittest.Shows(h, "This profile is not stopped") })
	t.Log("\n" + h.Screen().String())

	h.Press("u")
	h.ExpectText("Lift every stop")
	h.Press("y")
	kittest.Settle(t, h, func() bool { return kittest.Shows(h, "This profile is not stopped") })
}
