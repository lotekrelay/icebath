package tui

import (
	"context"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// outputSize returns the columns and rows command output has in the chat stream.
func outputSize(vp style.Size, sessionsOpen, modelsOpen bool) style.Size {
	wide := vp.W >= kit.WideFrom
	w, h := vp.W-2, vp.H-2
	if wide {
		w -= 2
		if vp.H >= kit.RoomyFrom {
			h -= 2
		}
		if sessionsOpen {
			w -= 36 // sidebar, divider, and pane padding
		}
		if modelsOpen {
			w -= 36 // right model picker sidebar and divider
		}
	}
	// Tool output is indented 4 columns with 1 of padding per side; the composer takes 3 rows plus 2 of spacing.
	return style.Size{W: max(w-6, 1), H: max(h-5, 1)}
}

// useSessionSize reports the output size to the server when a session opens and when the viewport changes.
func useSessionSize(c *state.Ctx, r *rt.Runtime, sess rt.SessionSnapshot, vp style.Size, sessionsOpen, modelsOpen bool) {
	size := state.UseDebounce(c, outputSize(vp, sessionsOpen, modelsOpen), 300*time.Millisecond)
	// Only a session this client can write to takes its size.
	mine, same := false, false
	if sess.Transcript != nil {
		st := sess.Transcript.State()
		mine = sess.Live && st.GetMine()
		same = int(st.GetColumns()) == size.W && int(st.GetRows()) == size.H
	}
	state.UseEffect(c, func() state.Cleanup {
		svcs := r.Services()
		if sess.SessionID == "" || !mine || same || svcs == nil || svcs.Agent == nil {
			return nil
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 8*time.Second)
			defer cancel()
			// The user did not ask for this, so a refusal is not shown.
			_, _ = svcs.Agent.Resize(bg, &agentv1.ResizeRequest{SessionId: sess.SessionID, Columns: int32(size.W), Rows: int32(size.H)})
		}()
		return nil
	}, state.On(r, sess.SessionID, mine, same, size))
}
